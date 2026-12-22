package network

import (
	"context"
	"fmt"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// No activation or password operations live here. Every pass starts with live
// state, so an upgrade or a lost API response needs no separate cleanup journal.
func (e *executor) retireWizard(ctx context.Context, r access.Registry, ns *core.Namespace, svc *core.Service, b access.WizardBinding, list *net.NetworkPolicyList) error {
	auth, err := r.Guarded(ctx, e.Installation)
	if err != nil {
		return err
	}
	if auth.Fences[ns.Name].UID != ns.UID || auth.Writers[access.Executor] != e.Account || e.WizardNamespace != ns.Name {
		return fmt.Errorf("unbound Wizard cleanup")
	}
	d, err := b.Workload(ctx, e.kube)
	if err != nil {
		return err
	}
	if svc.Spec.Type == core.ServiceTypeNodePort {
		access.CloseWizardPort(svc)
		if _, err = e.kube.CoreV1().Services(ns.Name).Update(ctx, svc, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	// The normal policy plan withdraws the dedicated ingress with UID and RV
	// preconditions. Wait for its read-back before removing the deny Server.
	if slices.ContainsFunc(list.Items, func(p net.NetworkPolicy) bool { return p.Name == wizardPolicy }) {
		return nil
	}
	// Reverse creation order within each route. Keep the deny Server until
	// every authorization, route and authentication has been withdrawn.
	resources := wizardObjects(ns.Name, b.Owner, b.Deployment, "", "")
	for _, kind := range []string{"AuthorizationPolicy", "HTTPRoute", "NetworkAuthentication", "Server"} {
		for _, item := range resources {
			if item.obj.GetKind() != kind {
				continue
			}
			if err := e.removeWizardPolicy(ctx, b, item); err != nil {
				return err
			}
		}
	}
	if d != nil {
		opts, err := wizardDelete(d)
		if err != nil {
			return err
		}
		return e.kube.AppsV1().Deployments(ns.Name).Delete(ctx, d.Name, opts)
	}
	return nil
}

func wizardDelete(o meta.Object) (meta.DeleteOptions, error) {
	uid, rv := o.GetUID(), o.GetResourceVersion()
	if uid == "" || rv == "" || o.GetDeletionTimestamp() != nil || len(o.GetFinalizers()) != 0 {
		return meta.DeleteOptions{}, fmt.Errorf("unstable Wizard object %s", o.GetName())
	}
	return meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}, nil
}

func (e *executor) removeWizardPolicy(ctx context.Context, b access.WizardBinding, item wizardResource) error {
	api := e.mesh.Resource(item.gvr).Namespace(item.obj.GetNamespace())
	name := item.obj.GetName()
	live, err := api.Get(ctx, name, meta.GetOptions{})
	if access.MissingObject(err, item.gvr.Group, item.gvr.Resource, name) {
		return nil
	}
	if err != nil {
		return err
	}
	if live.GroupVersionKind() != item.obj.GroupVersionKind() || live.GetName() != name || !b.OwnsPolicy(live) {
		return fmt.Errorf("foreign Wizard resource %s/%s", item.obj.GetKind(), name)
	}
	opts, err := wizardDelete(live)
	if err != nil {
		return err
	}
	return api.Delete(ctx, name, opts)
}
