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
	return reconcileRegistration(access.GuardName, func() error {
		return wh.syncAccessRegistration(ctx, ca, types.UID(uid))
	})
}

func (wh *Webhook) syncAccessRegistration(ctx context.Context, ca []byte, uid types.UID) error {
	authority, digest, err := (access.Registry{Client: wh.kubeClient}).Platform(ctx, uid)
	if err != nil {
		return err
	}
	desired, err := authority.Registration(ca, uid, digest)
	if err != nil {
		return err
	}
	configs := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	live, err := configs.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if wh.allocationClient != nil {
			r := access.Registry{Client: wh.kubeClient, Dynamic: wh.allocationClient}
			if err := r.BootstrapGrants(ctx, uid, desired.Annotations); err != nil {
				return err
			}
		}
		_, err = configs.Create(ctx, desired, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
		return err
	}
	if err != nil {
		return err
	}
	pins := authority.Pins(uid, digest)
	delete(pins, access.ScopeKey)
	if access.CheckGuardOwner(live, pins) != nil {
		return fmt.Errorf("foreign access guard or replaced writer")
	}
	// Retire the pre-upgrade snapshot without touching Helm's inventory or receipt.
	const legacyEntry = access.Group + "/entry-digest"
	_, legacy := live.Annotations[legacyEntry]
	if !legacy && live.Annotations[access.ScopeKey] == digest && live.Annotations[access.GuardCAKey] == desired.Annotations[access.GuardCAKey] && reflect.DeepEqual(live.Webhooks, desired.Webhooks) {
		return nil
	}
	delete(live.Annotations, legacyEntry)
	live.Annotations[access.ScopeKey] = digest
	live.Annotations[access.GuardCAKey] = desired.Annotations[access.GuardCAKey]
	live.Webhooks = desired.Webhooks
	_, err = configs.Update(ctx, live, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
	return err
}
