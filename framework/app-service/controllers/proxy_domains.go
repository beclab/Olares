package controllers

import (
	"context"
	"encoding/json"

	apps "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	proxyTypeAnnotation = "bytetrade.io/reverse-proxy-type"
	domainTenantIndex   = "olares.customDomainTenant"
)

// BFL can change only its own User. Project that change with the existing
// application writer, independently of user creation and LDAP synchronization.
func (r *UserController) watchProxyDomains(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &apps.Application{}, domainTenantIndex, domainTenants); err != nil {
		return err
	}
	changes := predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return e.Object.GetAnnotations()[proxyTypeAnnotation] != "" },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetAnnotations()[proxyTypeAnnotation] != e.ObjectNew.GetAnnotations()[proxyTypeAnnotation]
		},
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
	return ctrl.NewControllerManagedBy(mgr).Named("user-proxy-domains").For(&iam.User{}, builder.WithPredicates(changes)).Complete(reconcile.Func(r.syncProxyDomains))
}

func domainTenants(obj client.Object) []string {
	a := obj.(*apps.Application)
	if !apps.IsShared(a) {
		if a.Spec.Owner != "" && a.Spec.Settings["customDomain"] != "" {
			return []string{a.Spec.Owner}
		}
		return nil
	}
	var tenants []string
	for name, settings := range a.Spec.UserSettings {
		if settings["customDomain"] != "" {
			tenants = append(tenants, name)
		}
	}
	return tenants
}

func (r *UserController) syncProxyDomains(ctx context.Context, req reconcile.Request) (ctrl.Result, error) {
	var u iam.User
	if err := r.Get(ctx, req.NamespacedName, &u); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if u.DeletionTimestamp != nil {
		return ctrl.Result{}, nil
	}
	mode := u.Annotations[proxyTypeAnnotation]
	switch mode {
	case "public", "frp", "cloudflare", "external_network_off":
	default:
		return ctrl.Result{}, nil
	}
	var list apps.ApplicationList
	if err := r.List(ctx, &list, client.MatchingFields{domainTenantIndex: u.Name}); err != nil {
		return ctrl.Result{}, err
	}
	for i := range list.Items {
		a := &list.Items[i]
		if a.DeletionTimestamp != nil {
			continue
		}
		settings := a.Spec.Settings
		if apps.IsShared(a) {
			settings = a.Spec.UserSettings[u.Name]
		} else if a.Spec.Owner != u.Name {
			continue
		}
		var domains map[string]map[string]string
		if err := json.Unmarshal([]byte(settings["customDomain"]), &domains); err != nil {
			klog.Warningf("ignoring invalid custom domain settings for application %s", a.Name)
			continue
		}
		changed := false
		for _, entry := range domains {
			if entry["third_party_domain"] == "" || entry["reverse_proxy_type"] == mode {
				continue
			}
			entry["reverse_proxy_type"] = mode
			entry["cname_status"] = "pending"
			changed = true
		}
		if !changed {
			continue
		}
		raw, err := json.Marshal(domains)
		if err != nil {
			return ctrl.Result{}, err
		}
		before := a.DeepCopy()
		settings["customDomain"] = string(raw)
		if err := r.Patch(ctx, a, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}
