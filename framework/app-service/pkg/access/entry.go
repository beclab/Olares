package access

import (
	"strings"

	admission "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// EntryRoutes pins registry names to UIDs for a single namespace. An HTTPRoute
// may have one Gateway parent or one mesh Server parent, never both.
type EntryRoutes map[string]types.UID

func (e EntryRoutes) Owns(o *unstructured.Unstructured) bool {
	ref := metav1.GetControllerOf(o)
	if ref == nil || len(o.GetOwnerReferences()) != 1 || ref.Kind != "SharedRouteRegistry" || ref.APIVersion != "gateway.olares.io/v1alpha1" ||
		ref.UID == "" || e[ref.Name] != ref.UID || strings.HasPrefix(o.GetName(), "route-") {
		return false
	}
	shared := strings.HasPrefix(ref.Name, "shared-")
	if shared {
		if o.GetLabels()["app.kubernetes.io/managed-by"] != "app-service" || o.GetLabels()["app.kubernetes.io/instance"] != ref.Name {
			return false
		}
	} else if o.GetLabels()["gateway.olares.io/entry-registry"] != string(ref.UID) {
		return false
	}
	if o.GetAPIVersion() == "gateway.envoyproxy.io/v1alpha1" && o.GetKind() == "SecurityPolicy" {
		target, _, _ := unstructured.NestedMap(o.Object, "spec", "targetRef")
		_, many, _ := unstructured.NestedFieldNoCopy(o.Object, "spec", "targetRefs")
		suffix := "-entry-auth"
		if shared {
			suffix = "-jwt-authn"
			if _, ok, _ := unstructured.NestedMap(o.Object, "spec", "jwt"); !ok {
				return false
			}
		}
		return !many && o.GetName() == ref.Name+suffix && len(target) == 3 && target["group"] == "gateway.networking.k8s.io" && target["kind"] == "HTTPRoute" && target["name"] == ref.Name
	}
	if o.GetAPIVersion() != "gateway.networking.k8s.io/v1" || o.GetKind() != "HTTPRoute" {
		return false
	}
	parents, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
	if len(parents) != 1 {
		return false
	}
	p, _ := parents[0].(map[string]any)
	if len(p) != 5 || p["group"] != "gateway.networking.k8s.io" || p["kind"] != "Gateway" || p["name"] != "app-gateway" || p["namespace"] != "os-gateway" {
		return false
	}
	if shared {
		return o.GetName() == ref.Name && p["sectionName"] == "http"
	}
	return o.GetName() == ref.Name && p["sectionName"] == "l4-mtls" || o.GetName() == ref.Name+"-l4-authz" && p["sectionName"] == "l4-authz"
}

func meshParent(raw any, namespace string) bool {
	p, _ := raw.(map[string]any)
	return p["group"] == "policy.linkerd.io" && p["kind"] == "Server" && (p["namespace"] == nil || p["namespace"] == namespace)
}

func (f Fence) entry(req admission.AdmissionRequest, executor bool) bool {
	mesh := strings.HasPrefix(req.Name, "route-")
	if req.SubResource != "" || mesh != executor || !mesh && (f.EntryWriterUID == "" || req.UserInfo.UID != string(f.EntryWriterUID) || req.UserInfo.Username != "system:serviceaccount:os-framework:app-service-runtime") {
		return false
	}
	check := func(raw []byte) bool {
		var o unstructured.Unstructured
		if o.UnmarshalJSON(raw) != nil || o.GetNamespace() != req.Namespace || o.GetName() != req.Name {
			return false
		}
		gvk := o.GroupVersionKind()
		if gvk.Group != req.Resource.Group || gvk.Version != req.Resource.Version {
			return false
		}
		if !mesh {
			return f.EntryRoutes.Owns(&o)
		}
		parents, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
		if o.GetKind() != "HTTPRoute" || len(parents) != 1 || len(o.GetOwnerReferences()) != 0 {
			return false
		}
		return meshParent(parents[0], req.Namespace)
	}
	switch req.Operation {
	case admission.Create:
		return f.Ready && check(req.Object.Raw)
	case admission.Update:
		return f.Ready && check(req.OldObject.Raw) && check(req.Object.Raw)
	case admission.Delete:
		return check(req.OldObject.Raw)
	}
	return false
}
