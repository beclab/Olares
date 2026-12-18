//go:build accessenvtest

package webhook

import (
	"context"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"
)

func TestIsolatedWriterAdmission(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	paths, err := filepath.Glob("../../.olares/config/cluster/crds/*.access.olares.io.yaml")
	require.NoError(t, err)
	require.Len(t, paths, 3)
	env.CRDDirectoryPaths = append(paths, "../../.olares/config/cluster/crds/app.bytetrade.io_applications.yaml")
	for _, name := range []string{"servers.policy.linkerd.io", "authorizationpolicies.policy.linkerd.io", "meshtlsauthentications.policy.linkerd.io",
		"serverauthorizations.policy.linkerd.io", "httproutes.gateway.networking.k8s.io", "grpcroutes.gateway.networking.k8s.io"} {
		env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, "../../../app-gateway/.olares/config/cluster/crds/"+name+".yaml")
	}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	cfg.QPS, cfg.Burst = 100, 100
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	k, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	ns := access.Namespace
	create := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	r := access.Registry{Client: k, Dynamic: dc}
	workload := func(space, name, account string) access.Instance {
		t.Helper()
		namespace, err := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: space, Labels: map[string]string{"bytetrade.io/ns-owner": "alice"}}}, create)
		require.NoError(t, err)
		d, sa := accessWorkload(space, name, account)
		sa, err = k.CoreV1().ServiceAccounts(space).Create(ctx, sa, create)
		require.NoError(t, err)
		d, err = k.AppsV1().Deployments(space).Create(ctx, d, create)
		require.NoError(t, err)
		return access.Instance{Namespace: space, NamespaceUID: namespace.UID, Account: account, AccountUID: sa.UID, Application: name, WorkloadUID: d.UID}
	}
	src := workload("third", "reader", "reader")
	dst := workload("backend", "api", "receiver")
	_, err = k.CoreV1().Services(dst.Namespace).Create(ctx, accessService(), create)
	require.NoError(t, err)
	application := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"name": "reader", "appid": "reader", "isSysApp": false, "owner": "alice", "namespace": src.Namespace, "deployment": src.Application}}}
	application.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	application.SetName(appapi.AppResourceName(src.Application, src.Namespace))
	application.SetAnnotations(map[string]string{access.AccountKey: string(src.AccountUID), access.WorkloadKey: string(src.WorkloadUID)})
	_, err = dc.Resource(access.Applications).Create(ctx, application, create)
	require.NoError(t, err)
	source, err := r.Source(ctx, src.Namespace, src.NamespaceUID, map[string]string{"namespace": "third", "application": "reader", "serviceAccount": "reader"})
	require.NoError(t, err)
	require.Equal(t, src.WorkloadUID, source.Instance.WorkloadUID)
	set, policy := accessRelease(t)
	caps, found, err := unstructured.NestedSlice(set.Object, "spec", "capabilities")
	require.NoError(t, err)
	require.True(t, found)
	caps[0].(map[string]any)["allowedSources"] = []any{
		map[string]any{"type": "SystemApp", "application": "desktop", "serviceAccount": "desktop"},
		map[string]any{"type": "AppInstance", "namespace": "third", "application": "reader", "serviceAccount": "reader"},
	}
	caps = append(caps, map[string]any{"name": "preflight", "method": "OPTIONS", "path": "/read",
		"allowedSources": []any{map[string]any{"type": "AnySystemApp"}}})
	require.NoError(t, unstructured.SetNestedSlice(set.Object, caps, "spec", "capabilities"))
	target, err := r.Receiver(ctx, set, dst.NamespaceUID)
	require.NoError(t, err)

	scope := fmt.Sprintf("{%q:%q,%q:%q}", src.Namespace, string(src.NamespaceUID)+"/false", dst.Namespace, string(dst.NamespaceUID)+"/true")
	control, err := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{access.ManagedKey: "true"}, Annotations: map[string]string{access.NamespacesKey: scope}}}, create)
	require.NoError(t, err)
	t.Setenv("TRAFFIC_GUARD_UID", string(control.UID))
	accounts := k.CoreV1().ServiceAccounts(ns)
	for _, role := range access.WriterRoles() {
		_, err := accounts.Create(ctx, &core.ServiceAccount{ObjectMeta: role.ObjectMeta}, create)
		require.NoError(t, err)
		_, err = k.RbacV1().Roles(ns).Create(ctx, &role, create)
		require.NoError(t, err)
		binding := &rbac.RoleBinding{
			ObjectMeta: role.ObjectMeta,
			RoleRef:    rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: role.Name},
			Subjects:   []rbac.Subject{{Kind: "ServiceAccount", Namespace: ns, Name: role.Name}},
		}
		_, err = k.RbacV1().RoleBindings(ns).Create(ctx, binding, create)
		require.NoError(t, err)
	}
	wh := &Webhook{kubeClient: k, allocationClient: dc}
	server := httptest.NewTLSServer(wh.AccessValidator())
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	a, digest, err := r.Platform(ctx, control.UID)
	require.NoError(t, err)
	hooks, err := AccessRegistration(ca, a.Fences)
	require.NoError(t, err)
	hooks.Annotations = a.Pins(control.UID, digest)
	for j := range hooks.Webhooks {
		c := &hooks.Webhooks[j].ClientConfig
		c.URL = ptr.To(server.URL + *c.Service.Path)
		c.Service = nil
	}
	_, err = k.AdmissionregistrationV1().ValidatingWebhookConfigurations().Create(ctx, hooks, create)
	require.NoError(t, err)
	credentials := func(name string) *rest.Config {
		t.Helper()
		token, err := accounts.CreateToken(ctx, name, &auth.TokenRequest{Spec: auth.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(600))}}, create)
		require.NoError(t, err)
		limited := rest.AnonymousClientConfig(cfg)
		limited.BearerToken = token.Status.Token
		return limited
	}
	writer := func(name string) access.Registry {
		t.Helper()
		limited := credentials(name)
		pk, err := kubernetes.NewForConfig(limited)
		require.NoError(t, err)
		pd, err := dynamic.NewForConfig(limited)
		require.NoError(t, err)
		return access.Registry{Client: pk, Dynamic: pd}
	}
	sets := dc.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appcapabilitysets"}).Namespace(ns)
	bad := set.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(bad.Object, "other", "spec", "target", "service"))
	dry := create
	dry.DryRun = []string{metav1.DryRunAll}
	require.Eventually(t, func() bool {
		_, err := sets.Create(ctx, bad, dry)
		return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "objects."+access.Group)
	}, 10*time.Second, 100*time.Millisecond)

	t.Run("reject duplicate and null source rules before publication", func(t *testing.T) {
		duplicate := set.DeepCopy()
		duplicate.SetName("duplicate")
		rule := map[string]any{"type": "AnySystemApp"}
		for _, invalid := range []any{nil, []any{rule, rule}} {
			require.NoError(t, unstructured.SetNestedSlice(duplicate.Object, []any{map[string]any{
				"name": "query", "method": "GET", "path": "/query", "allowedSources": invalid,
			}}, "spec", "capabilities"))
			_, err := sets.Create(ctx, duplicate, dry)
			require.True(t, apierrors.IsForbidden(err), "%v", err)
			require.ErrorContains(t, err, "objects."+access.Group)
		}
	})
	exec := writer(access.Executor)
	h := projection.Handoff{Name: dst.Namespace, UID: dst.NamespaceUID, Exclusive: true}
	permissions, err := (projection.Installation{Network: []projection.Handoff{h, {Name: src.Namespace, UID: src.NamespaceUID, Exclusive: true}}, Mesh: []projection.MeshHandoff{{Handoff: h}}}).Permissions()
	require.NoError(t, err)
	for j, role := range permissions.Roles {
		_, err = k.RbacV1().Roles(role.Namespace).Create(ctx, &role, create)
		require.NoError(t, err)
		_, err = k.RbacV1().RoleBindings(role.Namespace).Create(ctx, &permissions.Bindings[j], create)
		require.NoError(t, err)
	}
	_, err = k.RbacV1().ClusterRoles().Create(ctx, &permissions.Namespaces, create)
	require.NoError(t, err)
	_, err = k.RbacV1().ClusterRoleBindings().Create(ctx, &permissions.Reader, create)
	require.NoError(t, err)
	policies := dc.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appaccesspolicies"}).Namespace(ns)
	// Exercise kubectl's default client-side apply with the temporary
	// control plane's own kubeconfig, then verify server-side apply too.
	dir := t.TempDir()
	path := filepath.Join(dir, "access.yaml")
	first, err := yaml.Marshal(set.Object)
	require.NoError(t, err)
	second, err := yaml.Marshal(policy.Object)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, append(append(first, "---\n"...), second...), 0600))
	submit := func() {
		t.Helper()
		_, stderr, err := env.ControlPlane.KubeCtl().Run("--cache-dir="+dir, "apply", "-f", path)
		require.NoError(t, err, "%s", stderr)
	}
	submit()
	apply := metav1.ApplyOptions{FieldManager: "kubectl"}
	_, err = sets.Apply(ctx, set.GetName(), set, apply)
	require.NoError(t, err)
	_, err = policies.Apply(ctx, policy.GetName(), policy, apply)
	require.NoError(t, err)
	c, err := exec.Catalog(ctx)
	require.NoError(t, err)
	require.NoError(t, exec.Bind(ctx, a, c))
	current := access.SystemRelease{Set: c.Sets[set.GetName()], Policy: c.Policies[policy.GetName()]}
	require.True(t, access.Published(current.Set))
	require.True(t, access.Published(current.Policy))
	t.Run("a second catalog cannot broaden the receiver", func(t *testing.T) {
		alias := set.DeepCopy()
		alias.SetName("less-restricted")
		require.NoError(t, unstructured.SetNestedSlice(alias.Object, []any{map[string]any{
			"name": "alias", "method": "GET", "path": "/read",
		}}, "spec", "capabilities"))
		_, err := sets.Create(ctx, alias, dry)
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.ErrorContains(t, err, "objects."+access.Group)
	})
	t.Run("authorize preflight separately and reject unknown capabilities", func(t *testing.T) {
		mixed := policy.DeepCopy()
		mixed.SetName("mixed")
		require.NoError(t, unstructured.SetNestedStringSlice(mixed.Object, []string{"read", "preflight"}, "spec", "system", "capabilities"))
		_, err := policies.Create(ctx, mixed, dry)
		require.NoError(t, err)
		other := mixed.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(other.Object, "another", "spec", "system", "source", "application"))
		_, err = policies.Create(ctx, other, dry)
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.ErrorContains(t, err, "objects."+access.Group)
		require.NoError(t, unstructured.SetNestedStringSlice(mixed.Object, []string{"read", "unknown"}, "spec", "system", "capabilities"))
		_, err = policies.Create(ctx, mixed, dry)
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.ErrorContains(t, err, "objects."+access.Group)
	})
	submit()
	repeated, err := sets.Apply(ctx, set.GetName(), set, apply)
	require.NoError(t, err)
	require.Equal(t, current.Set.GetUID(), repeated.GetUID())
	repeated, err = policies.Apply(ctx, policy.GetName(), policy, apply)
	require.NoError(t, err)
	require.Equal(t, current.Policy.GetUID(), repeated.GetUID())
	_, err = exec.Client.CoreV1().ConfigMaps(ns).List(ctx, metav1.ListOptions{})
	require.True(t, apierrors.IsForbidden(err))
	t.Run("separate request approval and issuance", func(t *testing.T) {
		registrar := writer(access.Registrar)
		resource := func(r access.Registry, plural string) dynamic.ResourceInterface {
			return r.Dynamic.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: plural}).Namespace(ns)
		}
		req := new(unstructured.Unstructured)
		require.NoError(t, req.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessRequest","metadata":{"name":"read","namespace":"os-app-access"},"spec":{"source":{"namespace":"third","application":"reader","serviceAccount":"reader"},"capabilities":["read"],"purpose":"import","targetRef":"api"}}`)))
		require.NoError(t, unstructured.SetNestedField(req.Object, time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "spec", "expiresAt"))
		requests := resource(registrar, "appaccessrequests")
		unsupported := req.DeepCopy()
		require.NoError(t, unstructured.SetNestedStringSlice(unsupported.Object, []string{"unknown"}, "spec", "capabilities"))
		_, err := requests.Create(ctx, unsupported, dry)
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.ErrorContains(t, err, "objects."+access.Group)
		require.NoError(t, unstructured.SetNestedStringSlice(unsupported.Object, []string{"read", "preflight"}, "spec", "capabilities"))
		_, err = requests.Create(ctx, unsupported, dry)
		require.True(t, apierrors.IsForbidden(err), "%v", err)
		require.ErrorContains(t, err, "objects."+access.Group)
		_, err = resource(exec, "appaccessrequests").Create(ctx, req, dry)
		require.True(t, apierrors.IsForbidden(err))
		request, err := requests.Create(ctx, req, create)
		require.NoError(t, err)
		_, err = requests.UpdateStatus(ctx, request, metav1.UpdateOptions{})
		require.True(t, apierrors.IsForbidden(err))
		app := access.Application{Request: request, Set: current.Set, Source: source.Instance, Target: target}
		receipt := access.Receipt{Reference: "approval-1", ApproverUID: a.Writers[access.Executor]}
		receipt.Scope, err = app.Scope()
		require.NoError(t, err)
		updateRequest := func(as access.Registry, field string, value map[string]any) (*unstructured.Unstructured, error) {
			t.Helper()
			next := request.DeepCopy()
			require.NoError(t, unstructured.SetNestedMap(next.Object, value, "status", field))
			return resource(as, "appaccessrequests").UpdateStatus(ctx, next, metav1.UpdateOptions{})
		}
		reservation := map[string]any{"phase": "Reserved"}
		_, err = updateRequest(exec, "issuance", reservation)
		require.True(t, apierrors.IsInvalid(err), "executor must wait for approval: %v", err)
		require.ErrorContains(t, err, "reservation after a recorded approval")
		approval := map[string]any{
			"outcome": "Approved", "receiptRef": receipt.Reference,
			"approverUID": string(receipt.ApproverUID), "scopeDigest": hex.EncodeToString(receipt.Scope[:]),
		}
		mode := func(value string) {
			t.Helper()
			control.Annotations[access.ApprovalModeKey] = value
			control, err = k.CoreV1().Namespaces().Update(ctx, control, metav1.UpdateOptions{})
			require.NoError(t, err)
		}
		key := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: ns, Name: request.GetName()}}
		worker := access.RequestReconciler{Registry: exec, Installation: control.UID, Executor: a.Writers[access.Executor]}
		stale := worker
		stale.Executor = "replaced"
		_, err = stale.Reconcile(ctx, key)
		require.ErrorContains(t, err, "identity changed")
		_, err = updateRequest(r, "decision", approval)
		require.True(t, apierrors.IsForbidden(err), "manual approval in automatic mode: %v", err)
		_, err = updateRequest(exec, "decision", approval)
		require.True(t, apierrors.IsForbidden(err), "forged automatic receipt: %v", err)
		for _, value := range []string{"invalid", "manual"} {
			mode(value)
			result, err := worker.Reconcile(ctx, key)
			require.NoError(t, err)
			require.Positive(t, result.RequeueAfter)
			stored, err := exec.Read(ctx, "appaccessrequests", key.Name)
			require.NoError(t, err)
			require.NotContains(t, stored.Object, "status")
			approval["receiptRef"] = "auto-" + string(request.GetUID())
			for _, actor := range []access.Registry{r, exec} {
				_, err = updateRequest(actor, "decision", approval)
				require.True(t, apierrors.IsForbidden(err), "%v", err)
			}
		}
		approval["receiptRef"] = receipt.Reference
		approval["scopeDigest"] = strings.Repeat("0", 64)
		_, err = updateRequest(r, "decision", approval)
		require.True(t, apierrors.IsForbidden(err), "manual scope mismatch: %v", err)
		approval["scopeDigest"] = hex.EncodeToString(receipt.Scope[:])
		request, err = updateRequest(r, "decision", approval)
		require.NoError(t, err)
		_, err = updateRequest(r, "issuance", reservation)
		require.True(t, apierrors.IsForbidden(err), "admin cannot issue: %v", err)
		request, err = updateRequest(exec, "issuance", reservation)
		require.NoError(t, err)
		app.Request = request
		want, err := app.Issue(receipt, receipt.ApproverUID, time.Now(), nil)
		require.NoError(t, err)
		issuedPolicies := resource(exec, "appaccesspolicies")
		_, err = resource(registrar, "appaccesspolicies").Create(ctx, want, dry)
		require.True(t, apierrors.IsForbidden(err))
		policy, err := issuedPolicies.Create(ctx, want, create)
		require.NoError(t, err)
		request, err = updateRequest(exec, "issuance", map[string]any{"phase": "Bound", "policyUID": string(policy.GetUID())})
		require.NoError(t, err)
		// Retrying reads the original binding and cannot reserve a second grant.
		request, err = exec.Read(ctx, "appaccessrequests", request.GetName())
		require.NoError(t, err)
		record, err := access.Issued(request)
		require.NoError(t, err)
		policy, err = exec.Read(ctx, "appaccesspolicies", "request-"+string(request.GetUID()))
		require.NoError(t, err)
		require.Equal(t, record.PolicyUID, policy.GetUID())
		app.Request = request
		_, err = app.InstanceScope(policy, record, receipt.ApproverUID, time.Now())
		require.NoError(t, err)
		_, err = updateRequest(exec, "issuance", reservation)
		require.True(t, apierrors.IsInvalid(err) || apierrors.IsForbidden(err))
		status := resource(exec, "appaccesspolicies")
		require.NoError(t, unstructured.SetNestedField(policy.Object, "Verified", "status", "phase"))
		_, err = status.UpdateStatus(ctx, policy, metav1.UpdateOptions{})
		require.True(t, apierrors.IsInvalid(err), "%v", err)
		require.ErrorContains(t, err, "status.phase")
		require.NoError(t, unstructured.SetNestedField(policy.Object, "Applied", "status", "phase"))
		require.NoError(t, unstructured.SetNestedField(policy.Object, policy.GetGeneration(), "status", "observedGeneration"))
		require.NoError(t, unstructured.SetNestedField(policy.Object, int64(1), "status", "matchedInstances"))
		require.NoError(t, unstructured.SetNestedField(policy.Object, time.Now().Add(time.Minute).UTC().Format(time.RFC3339), "status", "validUntil"))
		require.NoError(t, unstructured.SetNestedStringMap(policy.Object, map[string]string{source.Instance.Namespace: strings.Repeat("a", 64)}, "status", "identities"))
		policy, err = status.UpdateStatus(ctx, policy, metav1.UpdateOptions{})
		require.NoError(t, err)
		request, err = updateRequest(exec, "issuance", map[string]any{"phase": "Revoked", "policyUID": string(policy.GetUID())})
		require.NoError(t, err)
		revoked, err := access.Issued(request)
		require.NoError(t, err)
		require.True(t, revoked.Revoked)
		require.Equal(t, policy.GetUID(), revoked.PolicyUID)
		app.Request = request
		_, err = app.InstanceScope(policy, revoked, receipt.ApproverUID, time.Now())
		require.Error(t, err)
		require.NoError(t, unstructured.SetNestedField(policy.Object, "Revoked", "spec", "desiredState"))
		_, err = issuedPolicies.Update(ctx, policy, metav1.UpdateOptions{})
		require.NoError(t, err)
		_, err = updateRequest(exec, "issuance", reservation)
		require.True(t, apierrors.IsInvalid(err) || apierrors.IsForbidden(err))
		_, err = worker.Reconcile(ctx, key)
		require.NoError(t, err)
		stored, err := exec.Read(ctx, "appaccessrequests", key.Name)
		require.NoError(t, err)
		require.Equal(t, request.GetResourceVersion(), stored.GetResourceVersion())

		req.SetName("automatic")
		mode("")
		// Start the actual manager with its restricted identity. Its shared
		// watch must process requests even while Mesh lacks ready endpoints.
		restricted := credentials(access.Executor)
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- projection.Run(run, restricted, worker.Installation) }()
		defer func() {
			stop()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Error("controller did not stop")
			}
		}()
		waitBound := func(name string) *unstructured.Unstructured {
			t.Helper()
			var bound *unstructured.Unstructured
			require.Eventually(t, func() bool {
				obj, e := exec.Read(ctx, "appaccessrequests", name)
				if e != nil {
					return false
				}
				record, e := access.Issued(obj)
				if e != nil || record.Revoked {
					return false
				}
				saved, e := exec.Read(ctx, "appaccesspolicies", "request-"+string(obj.GetUID()))
				if e != nil || saved == nil || saved.GetUID() != record.PolicyUID {
					return false
				}
				bound = obj
				return true
			}, 12*time.Second, 100*time.Millisecond)
			return bound
		}
		request, err = requests.Create(ctx, req, create)
		require.NoError(t, err)
		request = waitBound(request.GetName())
		auto, err := access.Issued(request)
		require.NoError(t, err)
		require.Equal(t, "auto-"+string(request.GetUID()), auto.Receipt.Reference)
		require.Equal(t, a.Writers[access.Executor], auto.Receipt.ApproverUID)
		proof, _, err := unstructured.NestedMap(request.Object, "status", "decision")
		require.NoError(t, err)
		proof["outcome"] = "Withdrawn"
		request, err = updateRequest(r, "decision", proof)
		require.NoError(t, err)
		_, ok := access.ApprovalReference(request, time.Now())
		require.False(t, ok)
		mode("manual")
		req.SetName("denied")
		request, err = requests.Create(ctx, req, create)
		require.NoError(t, err)
		request, err = updateRequest(r, "decision", map[string]any{"outcome": "Denied"})
		require.NoError(t, err)
		denied := request
		req.SetName("reviewed")
		request, err = requests.Create(ctx, req, create)
		require.NoError(t, err)
		app.Request = request
		scope, err := app.Scope()
		require.NoError(t, err)
		approval["scopeDigest"] = hex.EncodeToString(scope[:])
		approval["receiptRef"] = "review-2"
		request, err = updateRequest(r, "decision", approval)
		require.NoError(t, err)
		manual, err := access.Issued(waitBound(request.GetName()))
		require.NoError(t, err)
		require.Equal(t, "review-2", manual.Receipt.Reference)
		deniedPolicy, err := exec.Read(ctx, "appaccesspolicies", "request-"+string(denied.GetUID()))
		require.NoError(t, err)
		require.Nil(t, deniedPolicy)
	})
	server.Close()
	_, err = sets.Create(ctx, bad, dry)
	require.True(t, apierrors.IsInternalError(err))
}
