package access

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func TestEntryAndMeshWriters(t *testing.T) {
	_, live := receiverFixture()
	ns := live.Namespace
	ns.Status.Phase = "Active"
	r := Registry{Client: fake.NewClientset(&ns)}
	f := Fence{UID: ns.UID, Ready: true, Mesh: true, EntryWriterUID: "writer", EntryRoutes: EntryRoutes{"sys-desktop": "srr"}}
	a := Authority{Writers: WriterGuard{Executor: "executor"}, Fences: map[string]Fence{ns.Name: f}}
	req := admission.AdmissionRequest{Namespace: ns.Name, Name: "sys-desktop", Operation: admission.Create, Resource: metav1.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}}
	req.UserInfo.Username, req.UserInfo.UID = "system:serviceaccount:os-framework:app-service-runtime", "writer"
	parent := map[string]any{"group": req.Resource.Group, "kind": "Gateway", "name": "app-gateway", "namespace": "os-gateway", "sectionName": "l4-mtls"}
	o := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"parentRefs": []any{parent}}}}
	o.SetAPIVersion("gateway.networking.k8s.io/v1")
	o.SetKind("HTTPRoute")
	o.SetNamespace(ns.Name)
	o.SetName(req.Name)
	o.SetLabels(map[string]string{"gateway.olares.io/entry-registry": "srr"})
	o.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "gateway.olares.io/v1alpha1", Kind: "SharedRouteRegistry", Name: req.Name, UID: "srr", Controller: ptr.To(true)}})
	check := func(want bool) {
		t.Helper()
		var err error
		req.Object.Raw, err = o.MarshalJSON()
		require.NoError(t, err)
		require.Equal(t, want, a.Admit(t.Context(), r, req, time.Now()))
	}
	check(true)
	req.UserInfo.UID = "replaced"
	check(false)
	req.UserInfo.UID = "writer"
	req.Operation = admission.Update
	check(false)
	req.OldObject.Raw = req.Object.Raw
	check(true)
	parent["sectionName"] = "l4-authz"
	check(false)
	req.Operation = admission.Delete
	check(true)
	req.UserInfo.Username, req.UserInfo.UID = "system:serviceaccount:"+Namespace+":"+Executor, "executor"
	check(false)
	req.Operation = admission.Create
	req.Name = "route-123"
	o.SetName(req.Name)
	o.SetOwnerReferences(nil)
	check(false)
	parent["kind"], parent["group"], parent["namespace"] = "Server", "policy.linkerd.io", ns.Name
	delete(parent, "sectionName")
	check(true)
}
