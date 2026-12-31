package access

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type incompleteInventory string

func (i incompleteInventory) Error() string { return "incomplete " + string(i) }

// InventoryError marks a failed or partial list. A failed informer read
// may have no Kubernetes status or transport error to classify.
func InventoryError(name string, err error) error {
	if err != nil {
		return fmt.Errorf("%w: %w", incompleteInventory(name), err)
	}
	return incompleteInventory(name)
}

// CompleteList checks versioned, unpaginated reads from the API server.
// Informer cache lists do not have the same metadata guarantees.
func CompleteList(list metav1.ListInterface) bool {
	remaining := list.GetRemainingItemCount()
	return list.GetResourceVersion() != "" && list.GetContinue() == "" && (remaining == nil || *remaining == 0)
}

// RetryableAPIError distinguishes an unavailable observation from a
// confirmed deletion, identity change or rejected authorization.
func RetryableAPIError(err error) bool {
	if err == nil || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return false
	}
	var transport net.Error
	var incomplete incompleteInventory
	return errors.As(err, &incomplete) || apierrors.IsResourceExpired(err) || apierrors.IsUnexpectedServerError(err) ||
		apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) ||
		apierrors.IsTooManyRequests(err) || apierrors.IsServiceUnavailable(err) ||
		apierrors.IsInternalError(err) || apierrors.IsConflict(err) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &transport)
}
