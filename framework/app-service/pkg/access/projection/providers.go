package projection

import (
	"context"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Only receiver-labelled candidates for this receiver are examined. Each
// candidate still requires fresh approval, workload and issuance reads.
func (i *Installation) attachRequests(ctx context.Context, r access.Registry, installation types.UID, live client.Reader) error {
	pinned := i.receivers
	if pinned == nil {
		return nil
	}
	// The receiver is a label, not a selectable API field. Filter on the server.
	list := new(unstructured.UnstructuredList)
	list.SetAPIVersion(access.Group + "/" + access.Version)
	list.SetKind("AppAccessRequestList")
	if err := live.List(ctx, list, client.InNamespace(access.Namespace), client.MatchingLabels{access.ReceiverNamespaceKey: i.Namespace}); err != nil {
		return access.InventoryError("provider candidates", err)
	}
	if remaining := list.GetRemainingItemCount(); list.GetContinue() != "" || remaining != nil && *remaining != 0 {
		return access.InventoryError("provider candidates", nil)
	}
	for n := range list.Items {
		req := &list.Items[n]
		record, err := access.Issued(req)
		if err != nil && access.Standalone(req) && value(req, "status", "decision", "outcome") == "Withdrawn" {
			record.PolicyUID = types.UID(value(req, "status", "issuance", "policyUID"))
			if record.PolicyUID != "" {
				record.Revoked = true
				err = nil
			}
		}
		if err != nil || req.GetDeletionTimestamp() != nil || !access.Standalone(req) && !pinned[types.UID(req.GetAnnotations()[access.Group+"/target-uid"])] {
			continue
		}
		policy, err := r.Read(ctx, "appaccesspolicies", "request-"+string(req.GetUID()))
		if err != nil {
			return err
		}
		if policy == nil || policy.GetUID() != record.PolicyUID || value(policy, "spec", "requestRef") != req.GetName() {
			continue
		}
		if access.Standalone(req) {
			i.Pins = append(i.Pins, policy)
			if _, approved := access.ApprovalReference(req); !approved || record.Revoked || len(pinned) == 0 || value(policy, "spec", "desiredState") == "Revoked" {
				i.Registrations = append(i.Registrations, Registration{Policy: policy})
				continue
			}
		} else if record.Revoked {
			continue
		}
		app, err := r.ResolveApplication(ctx, req, installation)
		if access.RetryableAPIError(err) {
			return err
		}
		if err != nil || app.Target.Namespace != i.Namespace || app.Target.NamespaceUID != i.UID || !pinned[app.Set.GetUID()] {
			if access.Standalone(req) {
				i.Registrations = append(i.Registrations, Registration{Policy: policy})
			}
			continue
		}
		i.Registrations = append(i.Registrations, Registration{Set: app.Set, Request: req, Policy: policy, Target: app.Target, Callers: []Caller{{Instance: app.Source, Selector: app.Selector}}})
	}
	return nil
}
