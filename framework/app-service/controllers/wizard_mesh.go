package controllers

import (
	"context"
	"fmt"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Create the deny listener first, then its route and authorization. On withdrawal,
// remove the anonymous authorization first. A Service recreation gets fresh grants.
func (r *NetworkPolicyReconciler) reconcileWizard(ctx context.Context, reader client.Reader, ns *core.Namespace) ([]netv1.NetworkPolicy, error) {
	if r.DynamicClient == nil || !catalog.WizardNamespace(ns.Name) {
		return nil, nil
	}
	var enrollment core.ConfigMap
	if err := reader.Get(ctx, client.ObjectKey{Namespace: "kube-system", Name: catalog.WizardEnrollment}, &enrollment); client.IgnoreNotFound(err) != nil {
		return nil, err
	}
	var svc core.Service
	active := catalog.WizardEnrolled(&enrollment, ns)
	if active {
		if err := reader.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: "wizard"}, &svc); client.IgnoreNotFound(err) != nil {
			return nil, err
		}
		active = catalog.WizardNodePort(&svc, ns.Name)
	}
	objects := frameworkmesh.WizardObjects(ns.Name)
	if !active {
		slices.Reverse(objects)
	}
	for i := range objects {
		want := &objects[i]
		gvr, err := frameworkmesh.Resource(want.GetKind())
		if err != nil {
			return nil, err
		}
		api := r.DynamicClient.Resource(gvr).Namespace(ns.Name)
		live, err := api.Get(ctx, want.GetName(), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			if !active {
				continue
			}
			want.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner, frameworkmesh.MigratedLabel: catalog.WizardEnrollment})
			want.SetOwnerReferences([]meta.OwnerReference{catalog.WizardServiceOwner(&svc)})
			if _, err = api.Create(ctx, want, meta.CreateOptions{}); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		owner := meta.GetControllerOf(live)
		if live.GetLabels()[catalog.OwnerLabel] != catalog.Owner || live.GetLabels()[frameworkmesh.MigratedLabel] != catalog.WizardEnrollment ||
			len(live.GetOwnerReferences()) != 1 || owner == nil || owner.APIVersion != "v1" || owner.Kind != "Service" || owner.Name != "wizard" || owner.UID == "" ||
			live.GetAnnotations()["meta.helm.sh/release-name"] != "" {
			if !active {
				continue
			}
			return nil, fmt.Errorf("unexpected owner of Wizard %s in %s", want.GetKind(), ns.Name)
		}
		if !active || owner.UID != svc.UID {
			uid, rv := live.GetUID(), live.GetResourceVersion()
			if err := api.Delete(ctx, live.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); client.IgnoreNotFound(err) != nil {
				return nil, err
			}
			if active {
				return nil, fmt.Errorf("waiting for previous Wizard Service grant in %s to retire", ns.Name)
			}
			continue
		}
		if live.GetDeletionTimestamp() != nil {
			return nil, fmt.Errorf("Wizard %s is terminating", want.GetKind())
		}
		if !frameworkPolicySpecMatches(want, live) {
			live.Object["spec"] = want.Object["spec"]
			if _, err = api.Update(ctx, live, meta.UpdateOptions{}); err != nil {
				return nil, err
			}
		}
	}
	if active {
		return []netv1.NetworkPolicy{catalog.WizardIngress(ns.Name)}, nil
	}
	return nil, nil
}
