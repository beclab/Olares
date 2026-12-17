package webhook

import (
	"context"
	"fmt"
	"reflect"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func (wh *Webhook) registerAccess(ctx context.Context, ca []byte, uid string) error {
	info, err := wh.kubeClient.Discovery().ServerVersion()
	if err != nil {
		return err
	}
	if supported, err := admissionMatchConditionsSupported(info.GitVersion); err != nil || !supported {
		return fmt.Errorf("access admission requires webhook match conditions")
	}
	authority, digest, err := (access.Registry{Client: wh.kubeClient}).Platform(ctx, types.UID(uid))
	if err != nil {
		return err
	}
	desired, err := AccessRegistration(ca, authority.Fences)
	if err != nil {
		return err
	}
	for i := range desired.Webhooks {
		if desired.Webhooks[i].ObjectSelector == nil {
			desired.Webhooks[i].ObjectSelector = &metav1.LabelSelector{}
		}
		if desired.Webhooks[i].NamespaceSelector == nil {
			desired.Webhooks[i].NamespaceSelector = &metav1.LabelSelector{}
		}
	}
	desired.Annotations = authority.Pins(types.UID(uid), digest)
	configs := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	live, err := configs.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// Never sign an inventory written before this admission boundary existed.
		if wh.allocationClient != nil {
			catalog, err := (access.Registry{Dynamic: wh.allocationClient}).Catalog(ctx)
			if err != nil {
				return err
			}
			if len(catalog.Sets)+len(catalog.Policies)+len(catalog.Requests) != 0 {
				return fmt.Errorf("access resources predate admission")
			}
		}
		_, err = configs.Create(ctx, desired, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
		return err
	}
	if err != nil {
		return err
	}
	pins := authority.Pins(types.UID(uid), digest)
	delete(pins, access.ScopeKey)
	if access.CheckGuard(live, pins) != nil {
		return fmt.Errorf("foreign access guard or replaced writer")
	}
	if live.Annotations[access.ScopeKey] == digest && reflect.DeepEqual(live.Webhooks, desired.Webhooks) {
		return nil
	}
	live.Annotations[access.ScopeKey] = digest
	live.Webhooks = desired.Webhooks
	_, err = configs.Update(ctx, live, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
	return err
}
