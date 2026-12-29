package webhook

import (
	"context"
	"reflect"

	v1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// Own the complete spec. Updating only the CA would leave a drifted
// failurePolicy, selector or match condition able to bypass review.
func (wh *Webhook) registerAccess(ctx context.Context, ca []byte) error {
	const name = "requests.access.olares.io"
	api := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	desired := []v1.ValidatingWebhook{{
		Name: name, FailurePolicy: ptr.To(v1.Fail), SideEffects: ptr.To(v1.SideEffectClassNone),
		MatchPolicy: ptr.To(v1.Exact), TimeoutSeconds: ptr.To[int32](10), AdmissionReviewVersions: []string{"v1"},
		NamespaceSelector: &meta.LabelSelector{}, ObjectSelector: &meta.LabelSelector{},
		ClientConfig: v1.WebhookClientConfig{CABundle: ca, Service: &v1.ServiceReference{Namespace: webhookServiceNamespace, Name: webhookServiceName, Port: ptr.To[int32](8433), Path: ptr.To("/app-service/v1/access/validate")}},
		Rules: []v1.RuleWithOperations{{Operations: []v1.OperationType{v1.Create, v1.Update}, Rule: v1.Rule{
			APIGroups: []string{"access.olares.io"}, APIVersions: []string{"v1alpha1"}, Resources: []string{"appaccessrequests", "appaccessrequests/status"}, Scope: ptr.To(v1.NamespacedScope),
		}}},
	}}
	existing, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = api.Create(ctx, &v1.ValidatingWebhookConfiguration{ObjectMeta: meta.ObjectMeta{Name: name}, Webhooks: desired}, meta.CreateOptions{})
		return err
	}
	if err != nil || reflect.DeepEqual(existing.Webhooks, desired) {
		return err
	}
	existing.Webhooks = desired
	_, err = api.Update(ctx, existing, meta.UpdateOptions{})
	return err
}
