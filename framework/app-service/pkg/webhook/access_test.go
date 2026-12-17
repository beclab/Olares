package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	adm "sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func accessWorkload(ns, name, account string) (*apps.Deployment, *core.ServiceAccount) {
	labels := map[string]string{"app": name}
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	d.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
	d.Spec.Template.Labels = labels
	d.Spec.Template.Spec = core.PodSpec{ServiceAccountName: account, Containers: []core.Container{{Name: "api", Image: "example.invalid/test"}}}
	return d, &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: account, Namespace: ns}}
}

func accessService() *core.Service {
	return &core.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "backend"},
		Spec:       core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": "api"}, Ports: []core.ServicePort{{Name: "api", Protocol: core.ProtocolTCP, Port: 6755, TargetPort: intstr.FromInt(6755)}}},
	}
}

func TestAccessValidationRead(t *testing.T) {
	var current access.Authority
	var failure error
	d, sa := accessWorkload("backend", "api", "receiver")
	svc := accessService()
	d.UID, sa.UID, svc.UID = "workload", "receiver", "service"
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: access.Group, Version: access.Version, Resource: "appcapabilitysets"}: "AppCapabilitySetList",
	})
	wh := &Webhook{kubeClient: fake.NewClientset(d, sa, svc), allocationClient: dc}
	validate := wh.accessValidator(func(context.Context, access.Registry, adm.Request) (access.Authority, error) { return current, failure })
	req := &admission.AdmissionRequest{UID: "review", Operation: admission.Create, Name: "api", Namespace: access.Namespace, Resource: metav1.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appcapabilitysets"}}
	req.UserInfo.Username = "system:admin"
	req.UserInfo.Groups = []string{"system:masters"}
	req.UserInfo.UID = "writer"
	set, _ := accessRelease(t)
	req.Object.Raw, _ = set.MarshalJSON()
	check := func(want bool) {
		t.Helper()
		body, err := json.Marshal(admission.AdmissionReview{TypeMeta: metav1.TypeMeta{APIVersion: "admission.k8s.io/v1", Kind: "AdmissionReview"}, Request: req})
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodPost, "/app-service/v1/access/validate", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		validate.ServeHTTP(response, request)
		var result admission.AdmissionReview
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.NotNil(t, result.Response)
		require.Equal(t, req.UID, result.Response.UID)
		require.Equal(t, want, result.Response.Allowed)
	}
	check(false)
	current = access.Authority{Fences: map[string]access.Fence{"backend": {UID: "backend", Mesh: true}}}
	check(true)
	req.UserInfo.Groups = nil
	check(false)
	req.UserInfo.Groups = []string{"system:masters"}
	req.UserInfo.Username = "system:serviceaccount:untrusted:default"
	check(false)
	req.UserInfo.Username = "system:admin"
	failure = errors.New("offline")
	check(false)
}

func accessRelease(t *testing.T) (*unstructured.Unstructured, *unstructured.Unstructured) {
	t.Helper()
	set, policy := new(unstructured.Unstructured), new(unstructured.Unstructured)
	require.NoError(t, set.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppCapabilitySet","metadata":{"name":"api","namespace":"os-app-access"},"spec":{"target":{"namespace":"backend","service":"api","portName":"api","serviceAccount":"receiver"},"capabilities":[{"name":"read","method":"GET","path":"/read"}]}}`)))
	require.NoError(t, policy.UnmarshalJSON([]byte(`{"apiVersion":"access.olares.io/v1alpha2","kind":"AppAccessPolicy","metadata":{"name":"read","namespace":"os-app-access"},"spec":{"system":{"targetRef":"api","capabilities":["read"],"source":{"namespaceType":"UserSpace","application":"desktop","serviceAccount":"desktop"}},"desiredState":"Active"}}`)))
	return set, policy
}

func TestAccessRegistration(t *testing.T) {
	_, err := AccessRegistration(nil, nil)
	require.Error(t, err)
	c, err := AccessRegistration([]byte("ca"), nil)
	require.NoError(t, err)
	require.Len(t, c.Webhooks, 1)
	for _, w := range c.Webhooks {
		require.EqualValues(t, "Fail", *w.FailurePolicy)
		require.EqualValues(t, "None", *w.SideEffects)
		require.Equal(t, "/app-service/v1/access/validate", *w.ClientConfig.Service.Path)
		require.Equal(t, "app-admission", w.ClientConfig.Service.Name)
		require.EqualValues(t, 8433, *w.ClientConfig.Service.Port)
		require.Nil(t, w.ObjectSelector)
	}
	require.Nil(t, c.Webhooks[0].NamespaceSelector)

}

func TestScopedAdmission(t *testing.T) {
	c, err := AccessRegistration([]byte("ca"), map[string]access.Fence{"source": {UID: "s"}, "target": {UID: "t", Mesh: true}})
	require.NoError(t, err)
	require.Len(t, c.Webhooks, 4)
	for j, w := range c.Webhooks[1:] {
		require.EqualValues(t, "Fail", *w.FailurePolicy)
		names := w.NamespaceSelector.MatchExpressions[0]
		require.Equal(t, "kubernetes.io/metadata.name", names.Key)
		if j < 1 {
			require.Equal(t, []string{"source", "target"}, names.Values)
		} else {
			require.Equal(t, []string{"target"}, names.Values)
		}
	}
	for _, ns := range []string{"", access.Namespace, "bad*"} {
		_, err = AccessRegistration([]byte("ca"), map[string]access.Fence{ns: {UID: "id"}})
		require.Error(t, err)
	}
}

func TestEntryAdmissionRequiresAPinnedWriter(t *testing.T) {
	f := access.Fence{UID: "ns", Mesh: true, EntryRoutes: access.EntryRoutes{"sys-auth": "auth"}}
	register := func() error {
		c, err := AccessRegistration([]byte("ca"), map[string]access.Fence{"source": f})
		if err == nil {
			require.Len(t, c.Webhooks, 5)
			require.Equal(t, []string{"securitypolicies"}, c.Webhooks[4].Rules[0].Resources)
		}
		return err
	}
	require.Error(t, register())
	f.EntryWriterUID = "writer"
	require.NoError(t, register())
}
