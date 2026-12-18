package systemaccess

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestWizardCompatibility(t *testing.T) {
	dir := t.TempDir()
	check := func(want bool, bad bool) {
		t.Helper()
		ok, err := Bundled(dir)
		require.Equal(t, want, ok)
		if bad {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
	}
	write := func(name, content string) {
		f := filepath.Join(dir, "wizard/config", name)
		require.NoError(t, os.MkdirAll(filepath.Dir(f), 0700))
		require.NoError(t, os.WriteFile(f, []byte(content), 0600))
	}
	check(false, true)
	write("settings/Chart.yaml", "")
	check(false, true)
	write("settings/Chart.yaml", "name: settings")
	check(false, false)
	marker := "os-framework/templates/deploy/traffic-controller.yaml"
	write(marker, "")
	check(false, true)
	write(marker, "controller")
	check(false, true)
	for _, name := range []string{"appcapabilitysets", "appaccesspolicies", "appaccessrequests"} {
		write("settings/templates/crds/"+name+".access.olares.io.yaml", name)
	}
	check(true, false)
}

func fixture(t *testing.T) (*installation, *core.Namespace, *admission.ValidatingWebhookConfiguration) {
	t.Helper()
	i := &installation{caller: "user-space-alice"}
	dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(DesktopRead), 4096)
	require.NoError(t, dec.Decode(&i.set))
	require.NoError(t, dec.Decode(&i.policy))
	raw := `{"os-framework":"target/true","os-gateway":"edge/false","user-space-alice":"source/false"}`
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-app-access", UID: "protected", Labels: map[string]string{group + "/managed": "true"}, Annotations: map[string]string{group + "/namespaces": raw}}}
	guard := &admission.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "access-guard", UID: "guard", Annotations: map[string]string{
		group + "/installation": "protected", group + "/scope": fmt.Sprintf("%x", sha256.Sum256([]byte(raw))),
	}}, Webhooks: []admission.ValidatingWebhook{{
		Name: "objects.access.olares.io", FailurePolicy: ptr.To(admission.Fail),
		ClientConfig: admission.WebhookClientConfig{CABundle: []byte("test-ca"), Service: &admission.ServiceReference{Namespace: "os-framework", Name: "app-admission", Path: ptr.To("/app-service/v1/access/validate"), Port: ptr.To(int32(8433))}},
		Rules: []admission.RuleWithOperations{{Operations: []admission.OperationType{admission.Create, admission.Update, admission.Delete}, Rule: admission.Rule{
			APIGroups: []string{group}, APIVersions: []string{"v1alpha2"}, Scope: ptr.To(admission.NamespacedScope), Resources: []string{"appcapabilitysets", "appaccesspolicies", "appaccesspolicies/status", "appcapabilitysets/status"},
		}}},
	}}}
	return i, ns, guard
}

// The fake client has no UID allocator or controller. The installer must
// send no status, and a response to Create is never evidence of readiness.
type recordingClient struct {
	client.Client
	writes     []string
	failPolicy bool
}

// Model a revocation while the first endpoint inventory is still empty.
type revokingClient struct {
	client.Client
	policy *unstructured.Unstructured
}

func (c *revokingClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*discovery.EndpointSliceList); ok && c.policy != nil {
		p := c.policy.DeepCopy()
		c.policy = nil
		if err := unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"); err != nil {
			return err
		}
		return c.Update(ctx, p)
	}
	return c.Client.List(ctx, list, opts...)
}

func (c *recordingClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	o := obj.(*unstructured.Unstructured)
	if o.Object["status"] != nil || o.GetUID() != "" || o.GetNamespace() != "os-app-access" || (&client.CreateOptions{}).ApplyOptions(opts).FieldValidation != metav1.FieldValidationStrict {
		return fmt.Errorf("unexpected installer write")
	}
	if c.failPolicy && o.GetKind() == "AppAccessPolicy" {
		return apierrors.NewServiceUnavailable("test interruption")
	}
	o.SetUID(types.UID("uid-" + o.GetName()))
	o.SetGeneration(1)
	c.writes = append(c.writes, o.GetName())
	return c.Client.Create(ctx, o, opts...)
}

func testingClient(objects ...client.Object) *recordingClient {
	for name, id := range map[string]types.UID{"user-space-alice": "source", "os-framework": "target", "os-gateway": "edge"} {
		objects = append(objects, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, UID: id}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}})
	}
	return &recordingClient{Client: fake.NewClientBuilder().WithObjects(objects...).Build()}
}

func install(ctx context.Context, c client.Client, user string, interval time.Duration) error {
	return installUserGrants(ctx, c, user, interval, false, DesktopRead)
}

func TestInstallWaitsAndResumes(t *testing.T) {
	i, ns, guard := fixture(t)
	c := testingClient(ns)
	ctx := t.Context()
	step := func(want string) {
		t.Helper()
		got, err := i.step(ctx, c)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	step("access admission registration")
	require.Empty(t, c.writes)
	require.NoError(t, c.Client.Create(ctx, guard))
	step("app-service-api-v1")
	c.failPolicy = true
	_, err := i.step(ctx, c)
	require.True(t, apierrors.IsServiceUnavailable(err))
	require.Equal(t, []string{"app-service-api-v1"}, c.writes)
	c.failPolicy = false
	i, _, _ = fixture(t)
	step("desktop-read-system-envs")
	step("controller publication and desktop identity")
	set, err := read(ctx, c, &i.set, &i.setUID)
	require.NoError(t, err)
	policy, err := read(ctx, c, &i.policy, &i.policyUID)
	require.NoError(t, err)
	require.Equal(t, "system-frontend", field(policy, "spec", "system", "source", "serviceAccount"))
	require.Equal(t, "olares-app", field(policy, "spec", "system", "source", "application"))
	require.Equal(t, "UserSpace", field(policy, "spec", "system", "source", "namespaceType"))
	require.Equal(t, set.GetName(), field(policy, "spec", "system", "targetRef"))
	require.Equal(t, "app-service-runtime", field(set, "spec", "target", "serviceAccount"))
	caps, _, err := unstructured.NestedSlice(set.Object, "spec", "capabilities")
	require.NoError(t, err)
	require.Equal(t, []any{map[string]any{
		"method": "GET", "name": "read-system-envs", "pathType": "Exact", "path": "/app-service/v1/systemenvs",
		"allowedSources": []any{map[string]any{"type": "SystemApp", "application": "olares-app", "serviceAccount": "system-frontend"}},
	}}, caps)
	stripped := set.DeepCopy()
	delete(caps[0].(map[string]any), "allowedSources")
	require.NoError(t, unstructured.SetNestedSlice(stripped.Object, caps, "spec", "capabilities"))
	require.ErrorContains(t, check(stripped, &i.set, &i.setUID), "conflicting system grant spec")
	set.Object["status"] = map[string]any{"publication": map[string]any{
		"uid": string(i.setUID), "receiver": map[string]any{
			"port": int64(6755), "targetPort": int64(6755), "namespaceUID": "target",
			"serviceUID": "service", "accountUID": "account", "workloadUID": "workload",
			"selector": map[string]any{"tier": "app-service"},
		},
	}}
	status := map[string]any{
		"publication": map[string]any{"uid": string(i.policyUID), "targetUID": string(i.setUID)},
		"phase":       "Applied", "observedGeneration": int64(1), "matchedInstances": int64(1),
		"identities": map[string]any{"user-space-alice": strings.Repeat("a", 64)},
		"validUntil": time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
	}
	policy.Object["status"] = status
	for _, k := range []string{"accountUID", "workloadUID", "serviceUID", "namespaceUID", "selector", "targetPort"} {
		incomplete := set.DeepCopy()
		unstructured.RemoveNestedField(incomplete.Object, "status", "publication", "receiver", k)
		require.False(t, i.applied(incomplete, policy, time.Now()), k)
	}
	for _, change := range []func(map[string]any){
		func(m map[string]any) { m["phase"] = "Blocked" },
		func(m map[string]any) { m["validUntil"] = time.Now().Add(-time.Minute).Format(time.RFC3339) },
		func(m map[string]any) { m["observedGeneration"] = int64(2) },
		func(m map[string]any) { m["identities"] = map[string]any{"user-space-bob": strings.Repeat("b", 64)} },
		func(m map[string]any) { m["publication"].(map[string]any)["targetUID"] = "foreign" },
	} {
		other := policy.DeepCopy()
		change(other.Object["status"].(map[string]any))
		require.False(t, i.applied(set, other, time.Now()))
	}
	require.NoError(t, c.Client.Update(ctx, set))
	require.NoError(t, c.Client.Update(ctx, policy))
	step("")
	deadline, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, install(deadline, c, "alice", time.Millisecond), context.DeadlineExceeded)
	for _, obj := range builtinObjects("") {
		require.NoError(t, c.Client.Create(ctx, obj))
	}
	require.NoError(t, install(ctx, c, "alice", time.Millisecond))
	// Publication of desktop permissions alone cannot unlock the launcher.
	boundedGrant, cancelGrant := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancelGrant()
	require.ErrorIs(t, installUserGrants(boundedGrant, c, "alice", time.Millisecond, false, DesktopRead, LauncherRead, DesktopOperations, DesktopVault, WizardVault), context.DeadlineExceeded)
	for _, pair := range []struct{ set, policy, sa string }{{"bfl-app-list-v1", "bfl-list-own-apps", "bytetrade-controller"}, {"desktop-operations-v1", "desktop-operations", "system-frontend"},
		{"vault-rpc-v1", "desktop-vault", "system-frontend"}, {"vault-rpc-v1", "wizard-vault", "bfl-wizard"}} {
		for _, old := range []*unstructured.Unstructured{set, policy} {
			next := &unstructured.Unstructured{}
			next.SetGroupVersionKind(old.GroupVersionKind())
			name := pair.set
			if old.GetKind() == "AppAccessPolicy" {
				name = pair.policy
			}
			require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "os-app-access", Name: name}, next))
			if next.GetKind() == "AppAccessPolicy" {
				require.Equal(t, pair.sa, field(next, "spec", "system", "source", "serviceAccount"))
				require.Equal(t, pair.set, field(next, "spec", "system", "targetRef"))
			}
			state, _, err := unstructured.NestedMap(old.Object, "status")
			require.NoError(t, err)
			pub := state["publication"].(map[string]any)
			pub["uid"] = string(next.GetUID())
			if next.GetKind() == "AppCapabilitySet" && pair.set == "vault-rpc-v1" {
				receiver := pub["receiver"].(map[string]any)
				receiver["port"], receiver["targetPort"] = int64(3000), int64(3000)
				receiver["selector"] = map[string]any{"app": "vault-server"}
				require.Equal(t, "bfl-vault", field(next, "spec", "target", "serviceAccount"))
			}
			if next.GetKind() == "AppAccessPolicy" {
				pub["targetUID"] = "uid-" + pair.set
			}
			if next.GetName() == "wizard-vault" {
				caps, _, _ := unstructured.NestedStringSlice(next.Object, "spec", "system", "capabilities")
				require.ElementsMatch(t, []string{"rpc", "preflight"}, caps)
				state["phase"] = "Blocked"
				state["reason"] = "NoVerifiedBinding"
				state["matchedInstances"] = int64(0)
				delete(state, "identities")
				delete(state, "validUntil")
				next.Object["status"] = state
				require.NoError(t, c.Client.Update(ctx, next))
				deadline, stop := context.WithTimeout(ctx, 50*time.Millisecond)
				require.ErrorIs(t, installUserGrants(deadline, c, "alice", time.Millisecond, false, WizardVault), context.DeadlineExceeded)
				stop()
				upgraded, cancelUpgrade := context.WithTimeout(ctx, time.Second)
				require.NoError(t, installUserGrants(upgraded, c, "alice", time.Millisecond, true, WizardVault))
				cancelUpgrade()
				state["phase"] = "Applied"
				state["reason"] = "ResourcesConverged"
				state["validUntil"] = time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
				state["matchedInstances"] = int64(1)
				state["identities"] = map[string]any{"user-space-alice": strings.Repeat("a", 64)}
			}
			next.Object["status"] = state
			require.NoError(t, c.Client.Update(ctx, next))
		}
	}
	require.Equal(t, []string{"app-service-api-v1", "desktop-read-system-envs", "bfl-app-list-v1", "desktop-operations-v1", "vault-rpc-v1", "wizard-vault", "bfl-list-own-apps", "desktop-operations", "desktop-vault"}, c.writes)
	installs, err := parseGrants("alice", false, SystemGrants())
	require.NoError(t, err)
	require.Greater(t, len(installs), 10)
	for n := range installs {
		grant := &installs[n]
		for range 3 {
			_, err := grant.step(ctx, c)
			require.NoError(t, err)
		}
		for _, old := range []*unstructured.Unstructured{set, policy} {
			next := &unstructured.Unstructured{}
			next.SetGroupVersionKind(old.GroupVersionKind())
			name := grant.set.GetName()
			if old.GetKind() == "AppAccessPolicy" {
				name = grant.policy.GetName()
			}
			require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "os-app-access", Name: name}, next))
			if next.Object["status"] != nil {
				continue
			}
			state, _, err := unstructured.NestedMap(old.Object, "status")
			require.NoError(t, err)
			pub := state["publication"].(map[string]any)
			pub["uid"] = string(next.GetUID())
			if next.GetKind() == "AppCapabilitySet" {
				p := map[string][2]int64{"api": {6755, 6755}, "authelia": {9091, 9091}, "appstore-backend": {81, 8080}, "chart-repo": {82, 82}}[field(next, "spec", "target", "portName")]
				require.Positive(t, p[0])
				rx := pub["receiver"].(map[string]any)
				rx["port"], rx["targetPort"] = p[0], p[1]
			} else {
				pub["targetUID"] = "uid-" + grant.set.GetName()
				state["identities"] = map[string]any{grant.caller: strings.Repeat("a", 64)}
				if grant.caller != "user-space-alice" {
					pub["sourceDigest"] = strings.Repeat("a", 64)
				}
			}
			next.Object["status"] = state
			require.NoError(t, c.Client.Update(ctx, next))
		}
		wait, err := grant.step(ctx, c)
		require.NoError(t, err)
		require.Empty(t, wait, grant.policy.GetName())
		if grant.caller != "user-space-alice" {
			target, err := read(ctx, c, &grant.set, &grant.setUID)
			require.NoError(t, err)
			source, err := read(ctx, c, &grant.policy, &grant.policyUID)
			require.NoError(t, err)
			require.NoError(t, unstructured.SetNestedField(source.Object, strings.Repeat("b", 64), "status", "publication", "sourceDigest"))
			require.False(t, grant.applied(target, source, time.Now()))
		}
	}
	both, stopBoth := context.WithTimeout(ctx, time.Second)
	defer stopBoth()
	require.NoError(t, Install(both, c, "alice"))
	bounded, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	revoke := &revokingClient{Client: c, policy: policy}
	require.ErrorContains(t, install(bounded, revoke, "alice", time.Millisecond), "permanently revoked")
	require.Nil(t, revoke.policy)

}

func TestRejectUnsafeBootstrap(t *testing.T) {
	for _, test := range []string{"unmanaged", "wrong registration", "ignored", "restricted", "create only", "unguarded status", "replaced namespace", "replaced source", "revoked", "foreign", "missing set", "replaced policy"} {
		t.Run(test, func(t *testing.T) {
			i, ns, guard := fixture(t)
			objs := []client.Object{ns, guard}
			p := i.policy.DeepCopy()
			p.SetUID("already-here")
			switch test {
			case "unmanaged":
				ns.Labels = nil
			case "wrong registration":
				guard.Annotations[group+"/installation"] = "foreign"
			case "ignored":
				guard.Webhooks[0].FailurePolicy = ptr.To(admission.Ignore)
			case "restricted":
				guard.Webhooks[0].ObjectSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"skip": "true"}}
			case "create only":
				guard.Webhooks[0].Rules[0].Operations = []admission.OperationType{admission.Create}
			case "unguarded status":
				guard.Webhooks[0].Rules[0].Resources = []string{"appcapabilitysets", "appaccesspolicies"}
			case "replaced namespace":
				i.namespaceUID = "lost"
			case "replaced source":
				i.callerUID = "lost"
			default:
				objs = append(objs, p)
				switch test {
				case "revoked":
					require.NoError(t, unstructured.SetNestedField(p.Object, "Revoked", "spec", "desiredState"))
				case "foreign":
					require.NoError(t, unstructured.SetNestedField(p.Object, "foreign", "spec", "system", "targetRef"))
				case "replaced policy":
					i.policyUID = "lost"
				}
			}
			c := testingClient(objs...)
			_, err := i.step(t.Context(), c)
			require.Error(t, err)
			require.Empty(t, c.writes)
		})
	}
}

func TestInstallDeadline(t *testing.T) {
	_, ns, g := fixture(t)
	g.Annotations[group+"/scope"] = "not-yet-registered"
	c := testingClient(ns, g)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, install(ctx, c, "alice", time.Millisecond), context.DeadlineExceeded)
	require.Empty(t, c.writes)
	require.ErrorContains(t, Install(t.Context(), c, "../alice"), "owner")
}

func TestCurrentWizardDoesNotInstallStaleTenantProxy(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"systemserver", "system-apps", ".backup", "wizard"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, n), 0700))
	}
	names, err := UserCharts(dir, true)
	require.NoError(t, err)
	require.Equal(t, []string{"system-apps", "wizard"}, names)
	old, err := UserCharts(dir, false)
	require.NoError(t, err)
	require.Contains(t, old, "systemserver")
}
