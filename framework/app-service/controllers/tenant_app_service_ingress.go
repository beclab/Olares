package controllers

import (
	"context"
	"fmt"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const userSystemPrefix = "user-system-"
const appServiceNamespace = "os-framework"

func tenantAppServiceIngressRequest(tenant string) []reconcile.Request {
	if security.TenantSystemServerAppServiceIngressName(tenant) == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: userSystemPrefix + tenant}}}
}

func networkPolicyReconcileRequests(np *netv1.NetworkPolicy) []reconcile.Request {
	requests := []reconcile.Request{{NamespacedName: client.ObjectKey{Name: np.Namespace}}}
	if np.Namespace == appServiceNamespace {
		if tenant, ok := strings.CutPrefix(np.Name, security.SystemServerAppServiceIngressName+"-"); ok {
			requests = append(requests, tenantAppServiceIngressRequest(tenant)...)
		}
	}
	return requests
}

func (r *NetworkPolicyReconciler) reconcileTenantAppServiceIngress(ctx context.Context, namespace string) (bool, error) {
	tenant, ok := strings.CutPrefix(namespace, userSystemPrefix)
	name := security.TenantSystemServerAppServiceIngressName(tenant)
	if !ok || name == "" {
		return false, nil
	}
	reader := r.ReadinessReader
	if reader == nil {
		reader = r.Client
	}
	if r.RetireTenantProxy {
		return false, r.updateTenantAppServiceIngress(ctx, reader, name, nil)
	}
	var owner corev1.Namespace
	if err := reader.Get(ctx, client.ObjectKey{Name: namespace}, &owner); client.IgnoreNotFound(err) != nil {
		return false, err
	}
	desired := security.TenantSystemServerAppServiceIngress(tenant, &owner)
	if desired.Name == "" {
		return false, r.updateTenantAppServiceIngress(ctx, reader, name, nil)
	}
	// Provision on User and namespace creation. User activation depends on
	// this transport and the launcher's separately managed Linkerd route.
	var user iamv1alpha2.User
	if err := reader.Get(ctx, client.ObjectKey{Name: tenant}, &user); client.IgnoreNotFound(err) != nil {
		return false, err
	}
	if user.UID == "" || !user.DeletionTimestamp.IsZero() {
		return false, r.updateTenantAppServiceIngress(ctx, reader, name, nil)
	}
	server := &unstructured.Unstructured{}
	server.SetGroupVersionKind(security.AppServiceAPIServerGVK)
	if err := reader.Get(ctx, client.ObjectKey{Namespace: appServiceNamespace, Name: "app-service-api"}, server); err != nil &&
		!apierrors.IsNotFound(err) && !meta.IsNoMatchError(err) {
		return false, err
	}
	// Recheck the Server periodically, including on installations where the
	// Linkerd CRD is not available yet.
	if !security.IsStrictAppServiceAPIServer(server) {
		return true, r.updateTenantAppServiceIngress(ctx, reader, name, nil)
	}
	var bootstrap netv1.NetworkPolicy
	err := reader.Get(ctx, client.ObjectKey{Namespace: appServiceNamespace, Name: security.SystemServerAppServiceIngressName}, &bootstrap)
	if client.IgnoreNotFound(err) != nil {
		return false, err
	}
	// Helm retains its existing owner/bootstrap grant. Write a separate
	// policy only when that grant does not already cover this tenant.
	if err == nil && security.HasSystemServerAppServiceIngressForTenant(&bootstrap, tenant, owner.UID) {
		return true, r.updateTenantAppServiceIngress(ctx, reader, name, nil)
	}
	desired.Labels[catalog.PolicyClassLabel] = "mesh-authorization"
	return true, r.updateTenantAppServiceIngress(ctx, reader, name, &desired)
}

func (r *NetworkPolicyReconciler) updateTenantAppServiceIngress(ctx context.Context, reader client.Reader, name string, desired *netv1.NetworkPolicy) error {
	var current netv1.NetworkPolicy
	key := client.ObjectKey{Namespace: appServiceNamespace, Name: name}
	err := reader.Get(ctx, key, &current)
	if apierrors.IsNotFound(err) {
		if desired != nil {
			return r.Create(ctx, desired)
		}
		return nil
	}
	if err != nil || !current.DeletionTimestamp.IsZero() {
		return err
	}
	if !security.IsTenantSystemServerAppServiceIngressOwned(&current) {
		if desired != nil {
			return fmt.Errorf("refusing to change tenant App Service NetworkPolicy %s owned by another writer", key)
		}
		return nil
	}
	if desired == nil || current.OwnerReferences[0].UID != desired.OwnerReferences[0].UID {
		return client.IgnoreNotFound(r.Delete(ctx, &current, client.Preconditions{UID: &current.UID, ResourceVersion: &current.ResourceVersion}))
	}
	if apiequality.Semantic.DeepEqual(current.Spec, desired.Spec) && current.Labels[catalog.PolicyClassLabel] == desired.Labels[catalog.PolicyClassLabel] {
		return nil
	}
	current.Labels[catalog.PolicyClassLabel] = desired.Labels[catalog.PolicyClassLabel]
	current.Spec = desired.Spec
	return r.Update(ctx, &current)
}
