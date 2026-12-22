package admission

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook"
	v1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/google/uuid"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
)

func deleteReview(t *testing.T, am *v1alpha1.ApplicationManager) *admissionv1.AdmissionResponse {
	t.Helper()
	raw, err := json.Marshal(am)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{sidecarWebhook: &webhook.Webhook{}}
	return h.validateApplicationManager(context.Background(), &admissionv1.AdmissionRequest{
		UID:       types.UID("delete-am"),
		Operation: admissionv1.Delete,
		OldObject: runtime.RawExtension{Raw: raw},
	}, uuid.New())
}

func TestValidateApplicationManagerAllowsRunningMarketApp(t *testing.T) {
	resp := deleteReview(t, &v1alpha1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "user-space-olaresid-market-app"},
		Spec:       v1alpha1.ApplicationManagerSpec{Source: string(api.Market)},
		Status:     v1alpha1.ApplicationManagerStatus{State: v1alpha1.Running},
	})
	if !resp.Allowed {
		t.Fatalf("delete of a running market application manager was denied: %#v", resp.Result)
	}
}
