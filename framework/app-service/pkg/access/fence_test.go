package access

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestFencedMutations(t *testing.T) {
	r, live := receiverFixture()
	p := live.Pods[0]
	live.Namespace.Status.Phase = core.NamespaceActive
	p.OwnerReferences[0].APIVersion = "apps/v1"
	p.OwnerReferences[0].Kind = "StatefulSet"
	p.OwnerReferences[0].Name = "api"
	p.Spec.NodeName = "one"
	sts := &apps.StatefulSet{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"}, ObjectMeta: metav1.ObjectMeta{Name: "api", UID: r.WorkloadUID, Namespace: r.Namespace}}
	registry := Registry{Client: fake.NewClientset(&live.Namespace, &live.Account, sts, &p)}
	w := ReservedWorkload{Instance: r.Instance, Selector: r.Selector, Creator: "controller", CreatorUID: "controller-uid"}
	f := Fence{UID: r.NamespaceUID, Ready: true, Mesh: true, Workloads: []ReservedWorkload{w}}
	a := Authority{Writers: WriterGuard{Executor: "executor"}, Fences: map[string]Fence{r.Namespace: f}}
	req := admission.AdmissionRequest{Namespace: r.Namespace, Operation: admission.Create, Resource: metav1.GroupVersionResource{Version: "v1", Resource: "pods"}}
	req.UserInfo.Username, req.UserInfo.UID = w.Creator, string(w.CreatorUID)
	allowed := func(obj any) bool {
		raw, err := json.Marshal(obj)
		require.NoError(t, err)
		req.Object.Raw = raw
		return a.Admit(t.Context(), registry, req, time.Now())
	}
	require.True(t, allowed(p))
	req.UserInfo.UID = "replaced"
	require.False(t, allowed(p))
	req.UserInfo.UID = string(w.CreatorUID)
	for _, change := range []func(*core.Pod){
		func(p *core.Pod) { p.Spec.ServiceAccountName = "unrelated" },
		func(p *core.Pod) { delete(p.Labels, "tier") },
		func(p *core.Pod) { p.Spec.HostNetwork = true },
		func(p *core.Pod) { p.OwnerReferences = nil },
		func(p *core.Pod) { p.OwnerReferences[0].Kind = "ReplicaSet" },
		func(p *core.Pod) { p.Annotations = map[string]string{"config.linkerd.io/skip-inbound-ports": "6755"} },
	} {
		other := p.DeepCopy()
		change(other)
		require.False(t, allowed(other))
	}
	ordinary := core.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: r.Namespace}}
	require.True(t, allowed(ordinary))
	f.Ready = false
	a.Fences[r.Namespace] = f
	require.False(t, allowed(ordinary))
	f.Ready = true
	a.Fences[r.Namespace] = f
	req.Operation = admission.Update
	// A normal Pod cannot acquire a reserved identity by changing labels,
	// even if the request supplies an enrolled controller reference.
	ordinary.UID = p.UID
	req.OldObject.Raw, _ = json.Marshal(ordinary)
	require.False(t, allowed(p))
	req.OldObject.Raw, _ = json.Marshal(p)
	require.False(t, allowed(ordinary))
	replaced := p.DeepCopy()
	replaced.UID = "reinstalled"
	require.False(t, allowed(replaced))
	foreign := p.DeepCopy()
	foreign.Namespace = "foreign"
	require.False(t, allowed(foreign))
	require.True(t, allowed(p))
	changed := p.DeepCopy()
	changed.Spec.Containers[0].Image = "other"
	require.False(t, allowed(changed))
	req.Resource.Group, req.Resource.Resource = "apps", "statefulsets"
	req.OldObject.Raw, _ = json.Marshal(sts)
	require.True(t, allowed(sts))
	sts.Spec.Template.Spec.ServiceAccountName = "other"
	require.False(t, allowed(sts))
	req.Operation = admission.Create
	req.Resource.Group, req.Resource.Resource, req.SubResource, req.Name = "", "serviceaccounts", "token", r.Account
	token := auth.TokenRequest{Spec: auth.TokenRequestSpec{BoundObjectRef: &auth.BoundObjectReference{APIVersion: "v1", Kind: "Pod", Name: p.Name, UID: p.UID}}}
	require.False(t, allowed(token))
	req.UserInfo.Groups = []string{"system:nodes"}
	req.UserInfo.Username = "system:node:one"
	require.True(t, allowed(token))
	req.UserInfo.Username = "system:node:two"
	require.False(t, allowed(token))
	token.Spec.BoundObjectRef = nil
	require.False(t, allowed(token))
	req.Name = "ordinary"
	require.True(t, allowed(token))
	req.SubResource = ""
	for _, tc := range []struct {
		group, resource string
		authorized      bool
	}{
		{"policy.linkerd.io", "servers", true},
		{"policy.linkerd.io", "serverauthorizations", false},
		{"gateway.networking.k8s.io", "httproutes", true},
		{"gateway.networking.k8s.io", "grpcroutes", false},
	} {
		req.Resource.Group, req.Resource.Resource = tc.group, tc.resource
		req.UserInfo.Username = "system:serviceaccount:" + Namespace + ":" + Executor
		req.UserInfo.UID = "legacy"
		require.False(t, allowed(nil))
		req.UserInfo.UID = "executor"
		require.Equal(t, tc.authorized, allowed(nil))
	}
	req.Resource.Group, req.Resource.Resource = "networking.k8s.io", "networkpolicies"
	in := net.NetworkPolicy{Spec: net.NetworkPolicySpec{PolicyTypes: []net.PolicyType{net.PolicyTypeIngress}}}
	out := net.NetworkPolicy{Spec: net.NetworkPolicySpec{PolicyTypes: []net.PolicyType{net.PolicyTypeEgress}}}
	mixed := in.DeepCopy()
	mixed.Spec.PolicyTypes = append(mixed.Spec.PolicyTypes, net.PolicyTypeEgress)
	req.UserInfo.UID = "legacy"
	require.False(t, allowed(out))
	actor := req.UserInfo.Username
	req.UserInfo.Username = "independent"
	require.True(t, allowed(out))
	require.False(t, allowed(mixed))
	req.Operation = admission.Update
	req.OldObject.Raw, _ = json.Marshal(out)
	require.True(t, allowed(out))
	require.False(t, allowed(in))
	req.OldObject.Raw, _ = json.Marshal(in)
	require.False(t, allowed(out))
	req.Operation = admission.Create
	req.UserInfo.Username = actor
	require.False(t, allowed(in))
	req.UserInfo.UID = "executor"
	require.True(t, allowed(in))
	require.False(t, allowed(out))
	require.False(t, allowed(mixed))
	req.Operation = admission.Update
	req.OldObject.Raw = req.Object.Raw
	require.False(t, allowed(in))
	req.OldObject.Raw = req.Object.Raw
	require.False(t, allowed(mixed))
	require.True(t, allowed(in))
	req.Operation = admission.Delete
	require.True(t, allowed(nil))
	req.OldObject.Raw, _ = json.Marshal(out)
	require.False(t, allowed(nil))
	req.Operation = admission.Create
	f.UID = "replaced"
	a.Fences[r.Namespace] = f
	require.False(t, allowed(in))
	delete(a.Fences, r.Namespace)
	require.False(t, allowed(in))
}

func TestProtectedIngressNames(t *testing.T) {
	for _, name := range []string{"infisical-mesh-inbound", "integration-mesh-inbound", "independent"} {
		req := admission.AdmissionRequest{Operation: admission.Create, Namespace: "os-protected"}
		p := net.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: req.Namespace}, Spec: net.NetworkPolicySpec{PolicyTypes: []net.PolicyType{net.PolicyTypeEgress}}}
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		req.Object.Raw = raw
		require.Equal(t, name == "independent", policyMutation(req, false))
	}
}
