//go:build accessenvtest

package access

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	runtimeSchema "k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"
)

const crdDir = "../../.olares/config/cluster/crds/"

func definitions(t *testing.T) []v1.CustomResourceDefinition {
	t.Helper()
	var defs []v1.CustomResourceDefinition
	for _, plural := range []string{"appcapabilitysets", "appaccessrequests", "appaccesspolicies"} {
		name := plural + ".access.olares.io"
		data, err := os.ReadFile(crdDir + name + ".yaml")
		require.NoError(t, err)
		require.NotContains(t, string(data), "{{")
		var def v1.CustomResourceDefinition
		require.NoError(t, yaml.UnmarshalStrict(data, &def))
		require.Equal(t, name, def.Name)
		require.Equal(t, "keep", def.Annotations["helm.sh/resource-policy"])
		require.Equal(t, def.Spec.Names.Kind+"List", def.Spec.Names.ListKind)
		require.Equal(t, v1.NoneConverter, def.Spec.Conversion.Strategy)
		defs = append(defs, def)
	}
	return defs
}

func TestFreshAccessStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	defs := definitions(t)
	for i := range defs {
		env.CRDs = append(env.CRDs, &defs[i])
	}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	cfg.QPS, cfg.Burst = 100, 100
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	_, err = client.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: Namespace}}, metav1.CreateOptions{})
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	resource := func(plural string) dynamic.ResourceInterface {
		return dc.Resource(runtimeSchema.GroupVersionResource{Group: Group, Version: Version, Resource: plural}).Namespace(Namespace)
	}
	sets, policies, requests := resource("appcapabilitysets"), resource("appaccesspolicies"), resource("appaccessrequests")
	create := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	update := metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict}
	release := desktopRelease(t)
	release.Set.SetUID("")
	release.Policy.SetUID("")
	actual, err := sets.Create(ctx, release.Set, create)
	require.NoError(t, err)
	stored, err := sets.Get(ctx, actual.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, actual.GetUID(), stored.GetUID())
	t.Run("source restrictions survive storage and cannot be widened", func(t *testing.T) {
		all := map[string]any{"type": "AnySystemApp"}
		system := map[string]any{"type": "SystemApp", "application": "olares-app", "serviceAccount": "system-frontend"}
		instance := map[string]any{"type": "AppInstance", "namespace": "third", "application": "reader", "serviceAccount": "reader-sa"}
		set := release.Set.DeepCopy()
		set.SetName("restricted")
		caps, _, err := unstructured.NestedSlice(set.Object, "spec", "capabilities")
		require.NoError(t, err)
		write := func(sources []any) {
			caps[0].(map[string]any)["allowedSources"] = sources
			require.NoError(t, unstructured.SetNestedSlice(set.Object, caps, "spec", "capabilities"))
		}
		for _, invalid := range [][]any{
			{}, {map[string]any{"type": "Other"}},
			{map[string]any{"type": "SystemApp", "application": "*", "serviceAccount": "reader-sa"}},
			{map[string]any{"type": "SystemApp", "application": "reader", "serviceAccount": "default"}},
			{map[string]any{"type": "AnySystemApp", "application": "reader"}},
			{map[string]any{"type": "SystemApp", "application": "reader"}},
			{map[string]any{"type": "SystemApp", "application": "reader", "serviceAccount": "reader-sa", "namespace": "third"}},
			{map[string]any{"type": "AppInstance", "application": "reader", "serviceAccount": "reader-sa"}},
		} {
			write(invalid)
			_, err := sets.Create(ctx, set, create)
			require.True(t, apierrors.IsInvalid(err), "%v: %v", invalid, err)
		}
		nullSet := set.DeepCopy()
		nullSet.SetName("null-sources")
		restrictRead(t, nullSet, nil)
		retained, err := sets.Create(ctx, nullSet, create)
		require.NoError(t, err)
		_, err = capabilityIndex(retained)
		require.ErrorContains(t, err, "allowedSources must be a non-empty list")
		write([]any{all, system, instance})
		restricted, err := sets.Create(ctx, set, create)
		require.NoError(t, err)
		current, err := sets.Get(ctx, restricted.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		require.True(t, SameSpec(current, set))
		current.Object["spec"] = stored.Object["spec"]
		_, err = sets.Update(ctx, current, update)
		require.True(t, apierrors.IsInvalid(err), "%v", err)
	})
	rejectStatus := func(t *testing.T, api dynamic.ResourceInterface, old *unstructured.Unstructured, status map[string]any) {
		t.Helper()
		next := old.DeepCopy()
		next.Object["status"] = status
		_, err := api.UpdateStatus(ctx, next, update)
		require.True(t, apierrors.IsInvalid(err), "%v: %v", status, err)
	}
	t.Run("publication pins the complete receiver once", func(t *testing.T) {
		rejectStatus(t, sets, stored, map[string]any{"publication": map[string]any{"uid": string(stored.GetUID())}})
		receiver, _ := receiverFixture()
		pub := map[string]any{"uid": string(stored.GetUID()), "receiver": receiver.Pin()}
		next := stored.DeepCopy()
		next.Object["status"] = map[string]any{"publication": pub}
		published, err := sets.UpdateStatus(ctx, next, update)
		require.NoError(t, err)
		_, err = PublishedReceiver(published)
		require.NoError(t, err)
		rejectStatus(t, sets, published, map[string]any{})
		pub["receiver"].(map[string]any)["serviceUID"] = "replacement"
		rejectStatus(t, sets, published, map[string]any{"publication": pub})
	})
	t.Run("capability methods round trip and resolve", func(t *testing.T) {
		set := release.Set.DeepCopy()
		set.SetName("methods")
		var defs []any
		var names []string
		var want []HTTPMatch
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"} {
			name := strings.ToLower(method)
			defs = append(defs, map[string]any{"name": name, "method": method, "path": "/items"})
			names = append(names, name)
			want = append(want, HTTPMatch{Method: method, Path: "/items"})
		}
		require.NoError(t, unstructured.SetNestedSlice(set.Object, defs, "spec", "capabilities"))
		_, err := sets.Create(ctx, set, create)
		require.NoError(t, err)
		saved, err := sets.Get(ctx, set.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		require.True(t, SameSpec(set, saved))
		got, err := resolveCapabilities(saved, names)
		require.NoError(t, err)
		require.Equal(t, want, got)

		set.SetName("invalid-method")
		for _, method := range []string{"", "*", "options", "OTHER", "CONNECT"} {
			defs[0].(map[string]any)["method"] = method
			require.NoError(t, unstructured.SetNestedSlice(set.Object, defs, "spec", "capabilities"))
			_, err = sets.Create(ctx, set, create)
			require.True(t, apierrors.IsInvalid(err), "%q: %v", method, err)
			_, err = resolveCapabilities(set, names)
			require.Error(t, err, method)
		}
	})
	t.Run("capabilities require a path and reject unknown constraints", func(t *testing.T) {
		set := release.Set.DeepCopy()
		set.SetName("invalid-capability")
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"} {
			fields := map[string]any{"name": "endpoint", "method": method}
			require.NoError(t, unstructured.SetNestedSlice(set.Object, []any{fields}, "spec", "capabilities"))
			_, err := sets.Create(ctx, set, create)
			require.True(t, apierrors.IsInvalid(err), "%s: %v", method, err)
			require.ErrorContains(t, err, ".path")
		}
		for key, value := range map[string]any{"host": "db.example.org", "port": int64(443)} {
			fields := map[string]any{"name": "endpoint", "method": "GET", "path": "/items", key: value}
			require.NoError(t, unstructured.SetNestedSlice(set.Object, []any{fields}, "spec", "capabilities"))
			_, err := sets.Create(ctx, set, create)
			require.True(t, apierrors.IsBadRequest(err), "%s: %v", key, err)
			require.ErrorContains(t, err, "unknown field")
		}
	})
	next := release.Policy
	unknown := next.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(unknown.Object, "forged", "spec", "system", "uid"))
	_, err = policies.Create(ctx, unknown, create)
	require.True(t, apierrors.IsBadRequest(err), "%v", err)
	actual, err = policies.Create(ctx, next, create)
	require.NoError(t, err)
	stored, err = policies.Get(ctx, actual.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, actual.GetUID(), stored.GetUID())
	t.Run("only applied reports carry consistent evidence", func(t *testing.T) {
		report := map[string]any{
			"phase": "Applied", "matchedInstances": int64(1), "observedGeneration": actual.GetGeneration(),
			"identities": map[string]any{"user-space-alice": strings.Repeat("a", 64)},
			"validUntil": time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
		}
		for _, field := range []string{"matchedInstances", "identities", "validUntil", "observedGeneration"} {
			value := report[field]
			delete(report, field)
			rejectStatus(t, policies, actual, report)
			report[field] = value
		}
		for _, phase := range []string{"Verified", "Revoked", "Blocked"} {
			report["phase"] = phase
			rejectStatus(t, policies, actual, report)
		}
		report["phase"], report["matchedInstances"] = "Applied", int64(2)
		rejectStatus(t, policies, actual, report)
		report["matchedInstances"] = int64(1)
		next := actual.DeepCopy()
		next.Object["status"] = report
		_, err := policies.UpdateStatus(ctx, next, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}})
		require.NoError(t, err)
	})
	require.NoError(t, unstructured.SetNestedField(actual.Object, "Revoked", "spec", "desiredState"))
	revoked, err := policies.Update(ctx, actual, update)
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(revoked.Object, "Active", "spec", "desiredState"))
	_, err = policies.Update(ctx, revoked, update)
	require.True(t, apierrors.IsInvalid(err), "%v", err)

	a, _, _ := applicationFixture(t)
	a.Request.SetUID("")
	request, err := requests.Create(ctx, a.Request, create)
	require.NoError(t, err)
	require.NotContains(t, request.Object, "status")
	t.Run("approval must precede reservation and binding", func(t *testing.T) {
		approval, _, err := unstructured.NestedMap(a.Request.Object, "status", "decision")
		require.NoError(t, err)
		reserved := map[string]any{"phase": "Reserved"}
		bound := map[string]any{"phase": "Bound", "policyUID": "policy"}
		for _, state := range []map[string]any{reserved, bound, {"phase": "Revoked"}} {
			rejectStatus(t, requests, request, map[string]any{"issuance": state})
			rejectStatus(t, requests, request, map[string]any{"decision": approval, "issuance": state})
		}
		approval["outcome"] = "Withdrawn"
		rejectStatus(t, requests, request, map[string]any{"decision": approval})
		approval["outcome"] = "Denied"
		rejectStatus(t, requests, request, map[string]any{"decision": approval})
		other := request.DeepCopy()
		other.SetResourceVersion("")
		other.SetUID("")
		other.SetName("denied")
		other, err = requests.Create(ctx, other, create)
		require.NoError(t, err)
		deny := map[string]any{"outcome": "Denied"}
		other.Object["status"] = map[string]any{"decision": deny}
		other, err = requests.UpdateStatus(ctx, other, update)
		require.NoError(t, err)
		rejectStatus(t, requests, other, map[string]any{"decision": deny, "issuance": reserved})
	})
	request.Object["status"] = a.Request.Object["status"]
	approved, err := requests.UpdateStatus(ctx, request, update)
	require.NoError(t, err)
	t.Run("approval alone cannot skip reservation", func(t *testing.T) {
		next := approved.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(next.Object, "Bound", "status", "issuance", "phase"))
		require.NoError(t, unstructured.SetNestedField(next.Object, "policy", "status", "issuance", "policyUID"))
		rejectStatus(t, requests, approved, next.Object["status"].(map[string]any))
	})
	require.NoError(t, unstructured.SetNestedField(approved.Object, "Reserved", "status", "issuance", "phase"))
	approved, err = requests.UpdateStatus(ctx, approved, update)
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(approved.Object, "Withdrawn", "status", "decision", "outcome"))
	withdrawn, err := requests.UpdateStatus(ctx, approved, update)
	require.NoError(t, err)
	rebind := withdrawn.DeepCopy()
	require.NoError(t, unstructured.SetNestedMap(rebind.Object, map[string]any{"phase": "Bound", "policyUID": "policy"}, "status", "issuance"))
	rejectStatus(t, requests, withdrawn, rebind.Object["status"].(map[string]any))
	require.NoError(t, unstructured.SetNestedField(withdrawn.Object, "Revoked", "status", "issuance", "phase"))
	withdrawn, err = requests.UpdateStatus(ctx, withdrawn, update)
	require.NoError(t, err)
	delete(withdrawn.Object, "status")
	_, err = requests.UpdateStatus(ctx, withdrawn, update)
	require.True(t, apierrors.IsInvalid(err), "%v", err)
	_, err = dc.Resource(runtimeSchema.GroupVersionResource{Group: Group, Version: "v1alpha1", Resource: "appaccessrequests"}).Namespace(Namespace).List(ctx, metav1.ListOptions{})
	require.True(t, apierrors.IsNotFound(err), "%v", err)
	t.Run("durable concurrent issuance", func(t *testing.T) {
		r := Registry{Client: client, Dynamic: dc}
		release.Set.SetName("second")
		release.Policy.SetName("second")
		require.NoError(t, unstructured.SetNestedField(release.Policy.Object, "second", "spec", "system", "targetRef"))
		set, err := r.create(ctx, "appcapabilitysets", release.Set)
		require.NoError(t, err)
		receiver, _ := receiverFixture()
		set, err = r.status(ctx, "appcapabilitysets", set, "publication", map[string]any{"uid": string(set.GetUID()), "receiver": receiver.Pin()})
		require.NoError(t, err)
		app, receipt, now := applicationFixture(t)
		app.Set = set
		app.Request.SetUID("")
		app.Request.SetName("second")
		delete(app.Request.Object, "status")
		require.NoError(t, unstructured.SetNestedField(app.Request.Object, "second", "spec", "targetRef"))
		app.Request, err = requests.Create(ctx, app.Request, create)
		require.NoError(t, err)
		receipt.Scope, err = app.Scope()
		require.NoError(t, err)
		require.NoError(t, r.approve(ctx, app, receipt, receipt.ApproverUID, now))
		issue := func() error { return r.issueOnce(ctx, app, receipt.ApproverUID, now) }
		results := make(chan error, 8)
		for range cap(results) {
			go func() { results <- issue() }()
		}
		var succeeded int
		for range cap(results) {
			err := <-results
			if err == nil {
				succeeded++
			} else if !apierrors.IsConflict(err) {
				require.ErrorContains(t, err, "uncommitted issuance")
			}
		}
		require.Positive(t, succeeded)
		require.NoError(t, issue())
		uid := app.Request.GetUID()
		readIssued := func() (Issuance, error) {
			req, err := r.currentRequest(ctx, app.Request)
			require.NoError(t, err)
			return Issued(req)
		}
		issued, err := readIssued()
		require.NoError(t, err)
		p, err := policies.Get(ctx, "request-"+string(uid), metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, issued.PolicyUID, p.GetUID())
		rejectStatus(t, policies, p, map[string]any{"publication": map[string]any{"uid": string(p.GetUID()), "targetUID": string(set.GetUID())}})
		require.NoError(t, r.revoke(ctx, app.Request))
		require.Error(t, issue())
		latest, err := readIssued()
		require.NoError(t, err)
		require.True(t, latest.Revoked)
		require.Equal(t, issued.PolicyUID, latest.PolicyUID)
	})
}
