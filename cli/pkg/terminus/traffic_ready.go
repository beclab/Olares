package terminus

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func helmOwned(obj meta.Object, name, namespace string) bool {
	a := obj.GetAnnotations()
	return a["meta.helm.sh/release-name"] == name && a["meta.helm.sh/release-namespace"] == namespace && obj.GetLabels()[managedBy] == "Helm"
}

func (r *Rollout) validReceipt(receipt *core.ConfigMap, owner, space types.UID) bool {
	a := receipt.Annotations
	return owner != "" && space != "" && r.uid != "" && receipt.UID != "" && receipt.DeletionTimestamp == nil && a[installation] == string(r.uid) && a[namespaceUID] == string(space) && a[ownerUID] == string(owner)
}

// WaitForAccess requests a fresh check after the tenant's Helm rollout.
// TPC owns policy interpretation. Never reuse a previous attempt's answer.
func (r *Rollout) WaitForAccess(ctx context.Context, c client.Client, user string, uid types.UID) error {
	ns := "user-space-" + user
	expected := r.sources[ns]
	if expected == "" {
		expected = r.workloads[ns]
	}
	if user == "" || uid == "" || expected == "" || r.uid == "" || len(r.projection) != 64 {
		return fmt.Errorf("incomplete access release")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	key := client.ObjectKey{Namespace: Namespace, Name: "entry-" + ns}
	var request string
	var receiptUID types.UID
	err := wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		var receipt core.ConfigMap
		if err := c.Get(ctx, key, &receipt); err != nil {
			return false, err
		}
		if !r.validReceipt(&receipt, uid, expected) {
			return false, fmt.Errorf("unverified access receipt")
		}
		if request != "" {
			if receipt.UID != receiptUID || receipt.Data["access-check"] != request {
				return false, fmt.Errorf("access check superseded")
			}
			if receipt.Data["access-ready"] != request {
				return false, nil
			}
		}
		var space core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: ns}, &space); err != nil {
			return false, err
		}
		account := new(unstructured.Unstructured)
		account.SetGroupVersionKind(users.GroupVersion().WithKind("User"))
		if err := c.Get(ctx, client.ObjectKey{Name: user}, account); err != nil {
			return false, err
		}
		if space.UID != expected || space.DeletionTimestamp != nil || space.Annotations[installation] != string(r.uid) || account.GetUID() != uid || account.GetDeletionTimestamp() != nil {
			return false, fmt.Errorf("tenant changed")
		}
		if request != "" {
			return true, nil
		}
		if receipt.Data == nil {
			receipt.Data = map[string]string{}
		}
		token := strings.Join([]string{r.projection, string(receipt.UID), string(uid), string(expected), deadline.UTC().Format(time.RFC3339), uuid.NewString()}, "/")
		receipt.Data["access-check"] = token
		if err := c.Update(ctx, &receipt); err != nil {
			if apierrors.IsConflict(err) {
				return false, nil
			}
			return false, err
		}
		request, receiptUID = token, receipt.UID
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for traffic controller confirmation for %s: %w", ns, err)
	}
	return nil
}
