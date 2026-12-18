package projection

import (
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Compile the shipped declarations through the normal receiver and caller checks.
func systemBinding(t *testing.T, file, policy string, callers ...access.Instance) (Listener, Binding) {
	t.Helper()
	f, err := os.Open("../builtin/" + file + ".yaml")
	require.NoError(t, err)
	defer f.Close()
	dec := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var b Binding
	for {
		o := new(unstructured.Unstructured)
		err := dec.Decode(o)
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		o.SetUID(types.UID(o.GetName()))
		if o.GetKind() == "AppCapabilitySet" {
			b.Set = o
		}
		if o.GetName() == policy {
			b.Policy = o
		}
	}
	require.NotNil(t, b.Set)
	require.NotNil(t, b.Policy)
	b.Registered = map[types.UID]access.Instance{}
	for _, i := range callers {
		b.Registered[i.InstallationUID] = i
		b.Callers = append(b.Callers, Caller{Instance: i})
		if i.NamespaceType == "Platform" {
			require.NoError(t, unstructured.SetNestedField(b.Policy.Object, i.Digest(), "status", "publication", "sourceDigest"))
		}
	}
	b.Release = &access.SystemRelease{Set: b.Set.DeepCopy(), Policy: b.Policy.DeepCopy()}
	target, _, err := unstructured.NestedStringMap(b.Set.Object, "spec", "target")
	require.NoError(t, err)
	ns, svc, sa := target["namespace"], target["service"], target["serviceAccount"]
	port := int32(9091)
	if svc == "vault-server" {
		port = 3000
	} else if svc == "app-service" {
		port = 6755
	}
	selector := map[string]string{"app": svc}
	b.Target = access.Receiver{Instance: access.Instance{Namespace: ns, NamespaceUID: "framework", Application: svc, Owner: "platform",
		Account: sa, AccountUID: "sa", InstallationUID: "work", WorkloadUID: "work"}, Service: svc, ServiceUID: "svc", Selector: selector, Port: port, TargetPort: port, PortName: target["portName"]}
	owner := func(uid types.UID) []meta.OwnerReference {
		return []meta.OwnerReference{{UID: uid, Controller: ptr.To(true)}}
	}
	b.Endpoints = access.Endpoints{
		Namespace: core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, UID: "framework"}},
		Account:   core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: sa, Namespace: ns, UID: "sa"}},
		Service: core.Service{ObjectMeta: meta.ObjectMeta{Name: svc, Namespace: ns, UID: "svc"}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: selector,
			Ports: []core.ServicePort{{Name: b.Target.PortName, Protocol: core.ProtocolTCP, Port: port, TargetPort: intstr.FromInt32(port)}}}},
		Pods: []core.Pod{{ObjectMeta: meta.ObjectMeta{Name: "receiver", Namespace: ns, UID: "pod", OwnerReferences: owner("work"), Labels: map[string]string{"app": svc, meshLabel: "os-mesh"}},
			Spec:   core.PodSpec{ServiceAccountName: sa, Containers: []core.Container{{Ports: []core.ContainerPort{{Protocol: core.ProtocolTCP, ContainerPort: port}}}}},
			Status: core.PodStatus{PodIPs: []core.PodIP{{IP: "10.0.0.5"}}, Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}}}},
		MeshPods: map[types.UID]bool{"pod": true},
		Slices: []discovery.EndpointSlice{{ObjectMeta: meta.ObjectMeta{Namespace: ns, OwnerReferences: owner("svc"), Labels: map[string]string{discovery.LabelServiceName: svc}},
			Ports:     []discovery.EndpointPort{{Name: &b.Target.PortName, Protocol: ptr.To(core.ProtocolTCP), Port: &port}},
			Endpoints: []discovery.Endpoint{{Addresses: []string{"10.0.0.5"}, Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}, TargetRef: &core.ObjectReference{Namespace: ns, Name: "receiver", UID: "pod", Kind: "Pod"}}}}},
	}
	return Listener{Namespace: ns, Workload: "work", Port: port, Selector: selector}, b
}

func tenantCaller(owner, app, account string) access.Instance {
	return access.Instance{Namespace: "user-space-" + owner, NamespaceType: "UserSpace", Owner: owner, Application: app, Account: account, NamespaceUID: types.UID(owner),
		InstallationUID: types.UID(app + "-" + owner), AccountUID: types.UID(account + "-" + owner), WorkloadUID: types.UID("pod-" + owner)}
}

func asJSON(t *testing.T, o unstructured.Unstructured, key string) string {
	t.Helper()
	data, err := json.Marshal(o.Object["spec"].(object)[key])
	require.NoError(t, err)
	return string(data)
}

func TestTenantResetAndRevocation(t *testing.T) {
	alice, bob := tenantCaller("alice", "bfl", "bytetrade-controller"), tenantCaller("bob", "bfl", "bytetrade-controller")
	l, b := systemBinding(t, "auth-access", "launcher-auth-access", alice, bob)
	compile := func() Output {
		out, err := Compile(map[string]types.UID{"os-framework": "framework", alice.Namespace: "alice", bob.Namespace: "bob"}, []Listener{l}, []Binding{b}, time.Now())
		require.NoError(t, err)
		return out
	}
	out := compile()
	require.Len(t, out.Mesh, 7)
	for _, i := range []access.Instance{alice, bob} {
		require.Equal(t, i.Digest(), out.matched[b.Policy.GetUID()][i.Namespace])
		seen := map[string]string{}
		for _, o := range out.Mesh {
			if o.GetAnnotations()[tenantAnnotation] != i.Owner {
				continue
			}
			seen[o.GetKind()] = o.GetName()
			switch o.GetKind() {
			case "HTTPRoute":
				require.JSONEq(t, `[{"matches":[{"method":"POST","path":{"type":"Exact","value":"/api/reset/`+i.Owner+`/password"}}]}]`, asJSON(t, o, "rules"))
			case "MeshTLSAuthentication":
				require.JSONEq(t, `[{"kind":"ServiceAccount","namespace":"`+i.Namespace+`","name":"bytetrade-controller"}]`, asJSON(t, o, "identityRefs"))
			}
		}
		require.Len(t, seen, 3)
		require.Equal(t, seen["HTTPRoute"], seen["AuthorizationPolicy"])
		require.Equal(t, seen["HTTPRoute"], seen["MeshTLSAuthentication"])
	}
	b.Callers[1].Instance.AccountUID = "replaced"
	out = compile()
	require.Len(t, out.Mesh, 4)
	require.NotContains(t, out.matched[b.Policy.GetUID()], bob.Namespace)
	require.NoError(t, unstructured.SetNestedField(b.Policy.Object, "Revoked", "spec", "desiredState"))
	out = compile()
	require.Empty(t, out.matched)
	require.Len(t, out.Mesh, 1)
	require.Equal(t, "Server", out.Mesh[0].GetKind())
	require.Equal(t, "deny", out.Mesh[0].Object["spec"].(object)["accessPolicy"])
}

func TestDesktopChecksLiveTenantBinding(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	alice := tenantCaller("alice", "olares-app", "system-frontend")
	const peer = "system-frontend.user-space-alice.serviceaccount.identity.os-mesh.cluster.local"
	control := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: access.Namespace, UID: "install",
		Annotations: map[string]string{access.NamespacesKey: `{"os-framework":"framework/true","user-space-alice":"alice/false"}`}}}
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: alice.Namespace, UID: alice.NamespaceUID}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
	sa := &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: alice.Account, Namespace: alice.Namespace, UID: alice.AccountUID}}
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	app.SetName(appapi.AppResourceName(alice.Application, alice.Namespace))
	app.SetUID(alice.InstallationUID)
	app.SetAnnotations(map[string]string{access.AccountKey: string(alice.AccountUID), access.WorkloadKey: string(alice.WorkloadUID)})
	app.Object["spec"] = map[string]any{"namespace": alice.Namespace, "name": alice.Application, "owner": alice.Owner, "isSysApp": true}
	objects := fake.NewClientBuilder().WithObjects(control, ns, sa, app)
	for file, policy := range map[string]string{"desktop-read": "desktop-read-system-envs", "desktop_operations": "desktop-operations"} {
		_, b := systemBinding(t, file, policy, alice)
		b.Set.Object["status"] = object{"publication": object{"uid": string(b.Set.GetUID()), "receiver": b.Target.Pin()}}
		b.Policy.SetGeneration(1)
		b.Policy.Object["status"] = object{
			"publication": object{"uid": string(b.Policy.GetUID()), "targetUID": string(b.Set.GetUID())},
			"phase":       "Applied", "observedGeneration": int64(1), "validUntil": now.Add(time.Minute).Format(time.RFC3339),
			"matchedInstances": int64(1), "identities": object{alice.Namespace: alice.Digest()},
		}
		objects.WithObjects(b.Set, b.Policy)
	}
	c := objects.Build()
	require.Equal(t, alice.Owner, DesktopOwner(ctx, c, control.UID, peer, now))
	require.Empty(t, DesktopOwner(ctx, c, control.UID, "system-frontend.user-space-bob.serviceaccount.identity.os-mesh.cluster.local", now))
	require.Empty(t, DesktopOwner(ctx, c, control.UID, peer, now.Add(time.Minute)))
	const path = "/app-service/v1/hami/api/vgpu/v1/gpus"
	require.Equal(t, alice.Owner, DesktopOperationOwner(ctx, c, control.UID, peer, "POST", path, now))
	require.Empty(t, DesktopOperationOwner(ctx, c, control.UID, peer, "DELETE", path, now))
	require.NoError(t, c.Delete(ctx, sa))
	sa.UID, sa.ResourceVersion = "replacement", ""
	require.NoError(t, c.Create(ctx, sa))
	require.Empty(t, DesktopOwner(ctx, c, control.UID, peer, now))
	require.Empty(t, DesktopOperationOwner(ctx, c, control.UID, peer, "POST", path, now))
}

func TestActivationGrants(t *testing.T) {
	wizard := tenantCaller("alice", "wizard", "bfl-wizard")
	gateway := access.Instance{Namespace: "os-gateway", NamespaceType: "Platform", NamespaceUID: "gateway", Owner: "platform", Application: "app-gateway", Account: "app-gateway-proxy", InstallationUID: "entry", WorkloadUID: "entry", AccountUID: "gateway-sa"}
	for _, tc := range []struct {
		file, policy string
		caller       access.Instance
		paths        []string
	}{
		{"auth-access", "wizard-auth-access", wizard, []string{"POST /api/firstfactor", "POST /api/secondfactor/totp", "POST /api/refresh"}},
		{"vault", "wizard-vault", wizard, []string{"OPTIONS ^/server/?$", "POST ^/server/?$"}},
		{"auth-access", "gateway-auth-access", gateway, []string{"GET /api/verify", "POST /api/verify"}},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			l, b := systemBinding(t, tc.file, tc.policy, tc.caller)
			names := map[string]types.UID{"os-framework": "framework", tc.caller.Namespace: tc.caller.NamespaceUID}
			out, err := Compile(names, []Listener{l}, []Binding{b}, time.Now())
			require.NoError(t, err)
			var paths []string
			for _, g := range out.grants {
				require.Equal(t, tc.caller.Namespace, g.Namespace)
				require.Equal(t, tc.caller.Account, g.Account)
				paths = append(paths, g.Match.Method+" "+g.Match.Path)
			}
			require.Subset(t, paths, tc.paths)
			if tc.caller == wizard {
				require.ElementsMatch(t, tc.paths, paths)
			}
			b.Endpoints.MeshPods["pod"] = false
			_, err = Compile(names, []Listener{l}, []Binding{b}, time.Now())
			require.Error(t, err)
		})
	}
}
