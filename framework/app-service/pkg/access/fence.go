package access

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	admission "k8s.io/api/admission/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
)

// Fence is installed only after writer handoff. The installer enrolls
// exact controller principals and ReplicaSet UIDs, not name prefixes.
type Fence struct {
	EntryWriterUID types.UID
	EntryRoutes    EntryRoutes
	UID            types.UID
	Ready, Mesh    bool
	Workloads      []ReservedWorkload
}

func (f Fence) reserved(p *core.Pod) (*ReservedWorkload, bool) {
	var match *ReservedWorkload
	for j := range f.Workloads {
		w := &f.Workloads[j]
		same := p.Spec.ServiceAccountName == w.Instance.Account
		selected := len(w.Selector) > 0 && labels.SelectorFromSet(w.Selector).Matches(labels.Set(p.Labels))
		if !same && !selected {
			continue
		}
		if match != nil || !same || !selected || len(w.Selector) == 0 || !w.Instance.complete() || w.Instance.NamespaceUID != f.UID || w.Instance.Namespace != p.Namespace {
			return nil, false
		}
		owner := metav1.GetControllerOf(p)
		if owner == nil || owner.Kind == "ReplicaSet" && !slices.Contains(w.ReplicaSets, owner.UID) {
			return nil, false
		}
		if p.Spec.HostNetwork || len(p.Spec.EphemeralContainers) > 0 || p.Labels["linkerd.io/control-plane-ns"] != "os-mesh" ||
			bypassesProxy(p) && !(w.applicationCaller && applicationPorts(p, 0, 0, 0)) {
			return nil, false
		}
		match = w
	}
	return match, true
}

func (w ReservedWorkload) live(ctx context.Context, r Registry, p *core.Pod) bool {
	i := w.Instance
	sa, err := r.Client.CoreV1().ServiceAccounts(i.Namespace).Get(ctx, i.Account, metav1.GetOptions{})
	if err != nil || sa.UID != i.AccountUID || sa.DeletionTimestamp != nil {
		return false
	}
	ok, err := i.controls(ctx, r.Client, p)
	return ok && err == nil
}

// Allow in-place upgrades such as image rollouts while keeping the bound
// workload identity, selector and mesh transport intact.
func (w ReservedWorkload) admitsTemplate(o *unstructured.Unstructured) bool {
	raw, found, err := unstructured.NestedMap(o.Object, "spec", "template")
	if err != nil || !found || len(w.Selector) == 0 || !w.Instance.complete() {
		return false
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return false
	}
	var tpl core.PodTemplateSpec
	if json.Unmarshal(b, &tpl) != nil {
		return false
	}
	if tpl.Spec.HostNetwork || tpl.Spec.ServiceAccountName != w.Instance.Account || !labels.SelectorFromSet(w.Selector).Matches(labels.Set(tpl.Labels)) {
		return false
	}
	if w.applicationCaller {
		return tpl.Annotations["config.linkerd.io/skip-subnets"] == ""
	}
	return tpl.Annotations["linkerd.io/inject"] == "enabled" && !bypassesTransport(w.Instance.Namespace, w.Instance.Account, tpl.Annotations)
}

func (f Fence) pod(ctx context.Context, r Registry, req admission.AdmissionRequest) bool {
	var p core.Pod
	if json.Unmarshal(req.Object.Raw, &p) != nil || p.Namespace != req.Namespace {
		return false
	}
	w, ok := f.reserved(&p)
	if !ok {
		return false
	}
	switch req.Operation {
	case admission.Create:
		if !f.Ready || req.SubResource != "" {
			return false
		}
		return w == nil || w.Creator != "" && w.CreatorUID != "" && req.UserInfo.Username == w.Creator && req.UserInfo.UID == string(w.CreatorUID) && w.live(ctx, r, &p)
	case admission.Update:
		var old core.Pod
		if json.Unmarshal(req.OldObject.Raw, &old) != nil || old.UID == "" || p.UID != old.UID {
			return false
		}
		previous, ok := f.reserved(&old)
		if !ok || previous != w {
			return false
		}
		return w == nil || reflect.DeepEqual(old.Spec, p.Spec) && reflect.DeepEqual(old.Labels, p.Labels) && reflect.DeepEqual(old.Annotations, p.Annotations) && reflect.DeepEqual(old.OwnerReferences, p.OwnerReferences)
	}
	return false
}

func (f Fence) token(ctx context.Context, r Registry, req admission.AdmissionRequest) bool {
	for _, w := range f.Workloads {
		if req.Name != w.Instance.Account {
			continue
		}
		var token auth.TokenRequest
		if json.Unmarshal(req.Object.Raw, &token) != nil || !slices.Contains(req.UserInfo.Groups, "system:nodes") {
			return false
		}
		ref := token.Spec.BoundObjectRef
		if ref == nil || ref.APIVersion != "v1" || ref.Kind != "Pod" || ref.Name == "" || ref.UID == "" {
			return false
		}
		pod, err := r.Client.CoreV1().Pods(req.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || pod.UID != ref.UID || pod.DeletionTimestamp != nil || pod.Spec.NodeName == "" || req.UserInfo.Username != "system:node:"+pod.Spec.NodeName {
			return false
		}
		owner, ok := f.reserved(pod)
		return ok && owner != nil && owner.Instance == w.Instance && w.live(ctx, r, pod)
	}
	return true
}

// IngressOnly is shared by the writer and its admission guard. Even an empty
// Egress rule list can isolate every selected Pod from external services.
func IngressOnly(spec net.NetworkPolicySpec) bool {
	return len(spec.PolicyTypes) == 1 && spec.PolicyTypes[0] == net.PolicyTypeIngress && len(spec.Egress) == 0
}

func policyMutation(req admission.AdmissionRequest, executor bool) bool {
	check := func(raw []byte) bool {
		var p net.NetworkPolicy
		if json.Unmarshal(raw, &p) != nil {
			return false
		}
		if executor {
			return IngressOnly(p.Spec)
		}
		if req.Namespace == "os-protected" && (p.Name == "infisical-mesh-inbound" || p.Name == "integration-mesh-inbound") {
			return false
		}
		return !slices.Contains([]string{"mesh-inbound", "allow-same-namespace", "entry-l4"}, p.Name) && len(p.Spec.PolicyTypes) == 1 && p.Spec.PolicyTypes[0] == net.PolicyTypeEgress && len(p.Spec.Ingress) == 0
	}
	switch req.Operation {
	case admission.Create:
		return check(req.Object.Raw)
	case admission.Update:
		return check(req.OldObject.Raw) && check(req.Object.Raw)
	case admission.Delete:
		return check(req.OldObject.Raw)
	}
	return false
}

// The namespace controller uses DeleteCollection (empty request name)
// as well as named DELETE. The API server supplies each stored object.
// Retain the namespace and registry pins until the namespace disappears.
func (f Fence) cleanup(ctx context.Context, r Registry, req admission.AdmissionRequest) bool {
	if !f.Mesh || req.Operation != admission.Delete || req.SubResource != "" || len(req.Object.Raw) != 0 ||
		(!ApplicationNamespace(req.Namespace) && !strings.HasPrefix(req.Namespace, "user-space-")) {
		return false
	}
	switch req.UserInfo.Username {
	case "system:serviceaccount:kube-system:namespace-controller":
		sa, err := r.Client.CoreV1().ServiceAccounts("kube-system").Get(ctx, "namespace-controller", metav1.GetOptions{})
		if err != nil || sa.DeletionTimestamp != nil || sa.UID == "" || string(sa.UID) != req.UserInfo.UID {
			return false
		}
	case "system:kube-controller-manager":
		// Clusters without per-controller credentials use this principal.
	default:
		return false
	}
	var old unstructured.Unstructured
	if old.UnmarshalJSON(req.OldObject.Raw) != nil || old.GetUID() == "" || old.GetResourceVersion() == "" ||
		old.GetNamespace() != req.Namespace || old.GetName() == "" || req.Name != "" && req.Name != old.GetName() ||
		old.GetKind() != req.Kind.Kind || old.GroupVersionKind().Group != req.Resource.Group ||
		old.GroupVersionKind().Version != req.Resource.Version || req.Kind.Group != req.Resource.Group || req.Kind.Version != req.Resource.Version {
		return false
	}
	switch req.Resource.Group {
	case "gateway.envoyproxy.io":
		return req.Resource.Resource == "securitypolicies" && f.EntryRoutes.Owns(&old)
	case "gateway.networking.k8s.io":
		if req.Resource.Resource == "httproutes" && old.GetKind() == "HTTPRoute" {
			if f.EntryRoutes.Owns(&old) {
				return true
			}
			parents, _, _ := unstructured.NestedSlice(old.Object, "spec", "parentRefs")
			return len(parents) == 1 && meshParent(parents[0], req.Namespace)
		}
		return req.Resource.Resource == "grpcroutes" && old.GetKind() == "GRPCRoute"
	case "policy.linkerd.io":
		switch req.Resource.Resource + "/" + old.GetKind() {
		case "servers/Server", "serverauthorizations/ServerAuthorization", "meshtlsauthentications/MeshTLSAuthentication",
			"authorizationpolicies/AuthorizationPolicy", "networkauthentications/NetworkAuthentication":
			return true
		}
	}
	return false
}

func (a Authority) fenced(ctx context.Context, r Registry, req admission.AdmissionRequest) bool {
	f, found := a.Fences[req.Namespace]
	if !found || f.UID == "" || req.Namespace == Namespace {
		return false
	}
	ns, err := r.Client.CoreV1().Namespaces().Get(ctx, req.Namespace, metav1.GetOptions{})
	if err != nil || ns.UID != f.UID {
		return false
	}
	if ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
		return ns.DeletionTimestamp != nil && ns.Status.Phase == core.NamespaceTerminating && f.cleanup(ctx, r, req)
	}
	executor := req.SubResource == "" && a.Writers[Executor] != "" && req.UserInfo.Username == "system:serviceaccount:"+Namespace+":"+Executor && req.UserInfo.UID == string(a.Writers[Executor])
	if wizardMutation(req) {
		return executor && a.admitWizard(ctx, r, ns, req)
	}
	switch req.Resource.Group {
	case "":
		switch req.Resource.Resource {
		case "pods":
			return f.pod(ctx, r, req)
		case "serviceaccounts":
			return req.SubResource == "token" && req.Operation == admission.Create && f.token(ctx, r, req)
		}
		return false
	case "apps":
		if req.Operation != admission.Update || req.SubResource != "" {
			return false
		}
		var prior, next unstructured.Unstructured
		if prior.UnmarshalJSON(req.OldObject.Raw) != nil || next.UnmarshalJSON(req.Object.Raw) != nil || prior.GetUID() == "" || next.GetUID() != prior.GetUID() {
			return false
		}
		for _, w := range f.Workloads {
			if w.Instance.WorkloadUID == prior.GetUID() {
				return reflect.DeepEqual(prior.GetOwnerReferences(), next.GetOwnerReferences()) && w.admitsTemplate(&next)
			}
			if slices.Contains(w.ReplicaSets, prior.GetUID()) {
				oldTemplate, _, _ := unstructured.NestedMap(prior.Object, "spec", "template")
				newTemplate, _, _ := unstructured.NestedMap(next.Object, "spec", "template")
				return oldTemplate != nil && reflect.DeepEqual(oldTemplate, newTemplate) && reflect.DeepEqual(prior.GetOwnerReferences(), next.GetOwnerReferences())
			}
		}
		return true
	case "networking.k8s.io":
		if !executor && req.UserInfo.Username == "system:serviceaccount:"+Namespace+":"+Executor {
			return false
		}
		return req.Resource.Resource == "networkpolicies" && req.SubResource == "" && policyMutation(req, executor)
	case "policy.linkerd.io":
		if req.Resource.Resource == "networkauthentications" {
			return executor && f.Mesh && ApplicationNamespace(req.Namespace) && strings.HasPrefix(req.Name, "route-agw-")
		}
		if !f.Mesh || !slices.Contains([]string{"servers", "meshtlsauthentications", "authorizationpolicies"}, req.Resource.Resource) {
			return false
		}
	case "gateway.envoyproxy.io":
		return f.Mesh && req.Resource.Resource == "securitypolicies" && f.entry(req, executor)
	case "gateway.networking.k8s.io":
		if !f.Mesh || req.Resource.Resource != "httproutes" {
			return false
		}
		if len(f.EntryRoutes) > 0 {
			return f.entry(req, executor)
		}
	default:
		return false
	}
	return executor
}
