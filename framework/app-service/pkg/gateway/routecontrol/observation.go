package routecontrol

import (
	"context"
	"errors"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// One synchronous reconciliation owns this reader. Keep read failures even
// when an identity or readiness check returns only a boolean. An incomplete
// view can neither replace a grant nor establish a new one.
type entryObservation struct {
	client.Client
	err       error
	receivers PendingReceivers
}

func (o *entryObservation) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	err := o.Client.Get(ctx, key, obj, opts...)
	// An API endpoint returning an unstructured 404 does not prove
	// that the requested object is gone.
	if apierrors.IsNotFound(err) {
		var status apierrors.APIStatus
		if !errors.As(err, &status) || status.Status().Details == nil || status.Status().Details.Name != key.Name || apierrors.HasStatusCause(err, metav1.CauseTypeUnexpectedServerResponse) {
			err = apierrors.NewServiceUnavailable("entry object read unavailable")
		}
	}
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) && !apierrors.IsUnauthorized(err) {
		o.err = err
	}
	return err
}

func (o *entryObservation) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	err := o.Client.List(ctx, list, opts...)
	if err == nil && list.GetContinue() != "" {
		err = errors.New("incomplete entry inventory")
	}
	if err != nil {
		o.err = err
	}
	return err
}

func observeEntry(c client.Client) *entryObservation {
	if o, ok := c.(*entryObservation); ok {
		return o
	}
	return &entryObservation{Client: c}
}

func (o *entryObservation) retry(err error) error {
	if o.err != nil {
		return o.err
	}
	if access.RetryableAPIError(err) {
		return err
	}
	return nil
}
