package admission

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestAdmissionListenerRouting(t *testing.T) {
	handler := Routes(&Handler{sidecarWebhook: &webhook.Webhook{}})

	const namespaceValidation = "/app-service/v1/appns/validate"
	for _, tc := range []struct {
		name    string
		path    string
		request admissionv1.AdmissionRequest
		allowed bool
	}{
		{
			name: "existing validating webhook",
			path: namespaceValidation,
			request: admissionv1.AdmissionRequest{
				Namespace: "default",
				Object:    runtime.RawExtension{Raw: []byte(`{"metadata":{"name":"test"}}`)},
			},
			allowed: true,
		},
		{
			name: "existing mutating webhook preserves denial",
			path: "/app-service/v1/sandbox/inject",
			request: admissionv1.AdmissionRequest{
				Namespace: "default",
				Object:    runtime.RawExtension{Raw: []byte(`{"spec":{"hostNetwork":true}}`)},
			},
		},
		{
			name: "catalog webhook",
			path: access.CatalogWebhookPath,
			request: admissionv1.AdmissionRequest{
				Namespace: access.PolicyNamespace,
				Operation: admissionv1.Create,
				Resource:  metav1.GroupVersionResource{Group: "access.olares.io", Version: "v1alpha1", Resource: "appcapabilitysets"},
				Object:    runtime.RawExtension{Raw: []byte(`{"spec":{"capabilities":[{"rules":[{"method":"GET","path":"/test"}]}]}}`)},
			},
			allowed: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.request.UID = "admission-test"
			body, err := json.Marshal(admissionv1.AdmissionReview{
				TypeMeta: metav1.TypeMeta{APIVersion: admissionv1.SchemeGroupVersion.String(), Kind: "AdmissionReview"},
				Request:  &tc.request,
			})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != http.StatusOK {
				t.Fatalf("admission request returned %d: %s", response.Code, response.Body)
			}
			var review admissionv1.AdmissionReview
			if err := json.Unmarshal(response.Body.Bytes(), &review); err != nil {
				t.Fatal(err)
			}
			if review.Response == nil || review.Response.UID != tc.request.UID || review.Response.Allowed != tc.allowed {
				t.Fatalf("unexpected admission response: %s", response.Body)
			}
		})
	}

	for _, tc := range []struct {
		name    string
		handler http.Handler
		method  string
		path    string
		status  int
	}{
		{"webhook listener rejects business read", handler, http.MethodGet, "/app-service/v1/users", http.StatusNotFound},
		{"webhook listener rejects business write", handler, http.MethodPost, "/app-service/v1/users", http.StatusNotFound},
		{"webhook listener rejects API docs", handler, http.MethodGet, "/app-service/v1/apidocs.json", http.StatusNotFound},
		{"webhook path is exact", handler, http.MethodPost, namespaceValidation + "/other", http.StatusNotFound},
		{"webhook listener rejects wrong method", handler, http.MethodGet, namespaceValidation, http.StatusMethodNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			tc.handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != tc.status {
				t.Fatalf("%s %s returned %d, want %d: %s", tc.method, tc.path, response.Code, tc.status, response.Body)
			}
		})
	}
}
