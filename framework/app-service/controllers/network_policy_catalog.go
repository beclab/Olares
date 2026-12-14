package controllers

import (
	"context"
	"fmt"
	"maps"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (r *NetworkPolicyReconciler) meshSources(ctx context.Context, namespace string) ([]unstructured.Unstructured, error) {
	var objects []unstructured.Unstructured
	enrolled := namespace == "os-platform" || len(rules.AdditionalReceivers(namespace)) > 0
	if !security.IsUserSpaceNamespaces(namespace) && !security.IsUserSystemNamespaces(namespace) && namespace != "os-framework" && namespace != "os-protected" && !enrolled {
		return nil, nil
	}
	if security.IsUserSystemNamespaces(namespace) {
		var svc core.Service
		err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "authelia-backend"}, &svc)
		if client.IgnoreNotFound(err) != nil {
			return nil, err
		}
		if err == nil && svc.DeletionTimestamp.IsZero() {
			fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&svc)
			if err != nil {
				return nil, err
			}
			o := unstructured.Unstructured{Object: fields}
			o.SetAPIVersion("v1")
			o.SetKind("Service")
			objects = append(objects, o)
		}
	}
	if r.DynamicClient == nil {
		return objects, nil
	}
	kinds := []schema.GroupVersionResource{{Group: "policy.linkerd.io", Version: "v1beta3", Resource: "servers"}}
	if namespace == "os-framework" || namespace == "os-protected" || enrolled {
		kinds = append(kinds, schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"})
		for _, resource := range []string{"meshtlsauthentications", "authorizationpolicies"} {
			kinds = append(kinds, schema.GroupVersionResource{Group: "policy.linkerd.io", Version: "v1alpha1", Resource: resource})
		}
	}
	for _, kind := range kinds {
		list, err := r.DynamicClient.Resource(kind).Namespace(namespace).List(ctx, meta.ListOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list %s in %s: %w", kind.Resource, namespace, err)
		}
		objects = append(objects, list.Items...)
	}
	return objects, nil
}

func (r *NetworkPolicyReconciler) reconcileCatalog(ctx context.Context, reader client.Reader, ns *core.Namespace) error {
	objects, err := r.meshSources(ctx, ns.Name)
	if err != nil {
		return err
	}
	var policies []netv1.NetworkPolicy
	add := func(class string, group []netv1.NetworkPolicy) {
		for i := range group {
			group[i].Labels[catalog.PolicyClassLabel] = class
		}
		policies = append(policies, group...)
	}
	middleware, err := catalog.MiddlewareIngress(ns.Name, func(name string) (*core.Service, error) {
		var svc core.Service
		err := reader.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: name}, &svc)
		return &svc, err
	})
	if err != nil {
		return err
	}
	// A missing or conflicting mesh grant must withdraw the browser transport.
	// Finish the catalog reconciliation before retrying the mesh error.
	wizard, wizardErr := r.reconcileWizard(ctx, reader, ns)
	add("mesh-authorization", wizard)
	add("middleware", middleware)
	add("platform-fixed", catalog.Static(ns.Name))
	add("mesh-authorization", catalog.LiveMeshPolicies(ns.Name, objects, r.RetireTenantProxy))
	add("namespace-transport", catalog.InternalIngress(ns))
	var list netv1.NetworkPolicyList
	if err := reader.List(ctx, &list, client.InNamespace(ns.Name)); err != nil {
		return err
	}
	live := make(map[string]*netv1.NetworkPolicy, len(list.Items))
	for i := range list.Items {
		live[list.Items[i].Name] = &list.Items[i]
	}
	wanted := map[string]*netv1.NetworkPolicy{}
	for i := range policies {
		p := &policies[i]
		if r.RetireTenantProxy {
			catalog.WithdrawTenantProxy(p)
		}
		if tenant := p.Labels[catalog.TenantSourceLabel]; tenant != "" {
			var space core.Namespace
			err := reader.Get(ctx, client.ObjectKey{Name: "user-space-" + tenant}, &space)
			if client.IgnoreNotFound(err) != nil {
				return err
			}
			if err != nil || space.UID == "" || !space.DeletionTimestamp.IsZero() || space.Labels[security.NamespaceOwnerLabel] != tenant || space.Labels[security.NamespaceTypeLabel] != security.UserSpace {
				continue
			}
			p.Labels[catalog.BFLNamespaceUIDLabel] = string(space.UID)
		}
		p.Name = catalog.Prefix + p.Name
		p.Labels[catalog.OwnerLabel] = catalog.Owner
		wanted[p.Name] = p
		if err := r.writeCatalogPolicy(ctx, live[p.Name], p); err != nil {
			return err
		}
		legacy := strings.TrimPrefix(p.Name, catalog.Prefix)
		if err := r.retireHelmTransport(ctx, reader, live[legacy], p); err != nil {
			return err
		}
	}
	for _, p := range live {
		if ns.Name == "os-platform" && catalog.IsRetiredMiddlewareName(p.Name) {
			replacement := catalog.SupersededMiddlewareIngress(p)
			if replacement == "" || p.DeletionTimestamp != nil {
				continue
			}
			desired := wanted[replacement]
			if desired == nil {
				return fmt.Errorf("missing middleware replacement %s/%s", ns.Name, replacement)
			}
			if err := r.deleteAfterReplacement(ctx, reader, p, desired); err != nil {
				return err
			}
			continue
		}
		if ns.Name == "os-framework" && retiredMarketGrant(p) {
			// The aggregate Market policy was applied above. Revoke the
			// per-User grants even if the tenant was disabled while offline.
			if err := r.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}); client.IgnoreNotFound(err) != nil {
				return err
			}
			continue
		}
		if p.Labels[catalog.OwnerLabel] != catalog.Owner {
			continue
		}
		if wanted[p.Name] != nil || !strings.HasPrefix(p.Name, catalog.Prefix) || len(p.OwnerReferences) > 0 || p.Annotations["meta.helm.sh/release-name"] != "" {
			continue
		}
		if err := r.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return wizardErr
}

func retiredMarketGrant(p *netv1.NetworkPolicy) bool {
	tenant := p.Labels[security.MarketTenantLabel]
	owner := meta.GetControllerOf(p)
	return tenant != "" && p.Name == "market-backend-tenant-"+tenant && p.UID != "" &&
		p.Labels[catalog.OwnerLabel] == security.RouteControlManagedByValue && p.Labels[security.RouteControlComponentLabel] == security.MarketTenantComponentValue &&
		len(p.OwnerReferences) == 1 && owner != nil && owner.APIVersion == "iam.kubesphere.io/v1alpha2" && owner.Kind == "User" && owner.Name == tenant && owner.UID != "" &&
		p.Annotations["meta.helm.sh/release-name"] == "" && !security.NetworkPolicyIsolatesEgress(p)
}

func (r *NetworkPolicyReconciler) writeCatalogPolicy(ctx context.Context, live, p *netv1.NetworkPolicy) error {
	key := client.ObjectKeyFromObject(p)
	if live == nil {
		return r.Create(ctx, p)
	}
	if !live.DeletionTimestamp.IsZero() || live.Labels[catalog.OwnerLabel] != catalog.Owner || len(live.OwnerReferences) != 0 || live.Annotations["meta.helm.sh/release-name"] != "" {
		return fmt.Errorf("unexpected NetworkPolicy owner or pending deletion at %s", key)
	}
	if equality.Semantic.DeepEqual(live.Spec, p.Spec) && maps.Equal(live.Labels, p.Labels) {
		return nil
	}
	live.Spec = p.Spec
	live.Labels = p.Labels
	return r.Update(ctx, live)
}

// Old bootstrap objects and Helm hooks can outlive their chart. Keep the old
// object through the replacement write and a fresh API read, including retries.
func (r *NetworkPolicyReconciler) retireHelmTransport(ctx context.Context, reader client.Reader, old, desired *netv1.NetworkPolicy) error {
	if old == nil {
		return nil
	}
	release := old.Annotations["meta.helm.sh/release-name"]
	ownerNS := old.Annotations["meta.helm.sh/release-namespace"]
	bootstrap := release == "olares-network-bootstrap" && ownerNS == "os-mesh"
	hook := old.Annotations["helm.sh/hook"] != "" && release != "" && (ownerNS == desired.Namespace || release == "os-framework" && ownerNS == "os-framework")
	headscale := old.Labels[catalog.OwnerLabel] == "app-service" && old.Labels["app"] == "headscale" &&
		old.Labels[security.RouteControlComponentLabel] == security.RouteControlComponentValue &&
		old.Annotations["helm.sh/hook"] == "pre-install,pre-upgrade" && strings.HasPrefix(old.Name, "olares-platform-headscale")
	jwks := old.Name == "olares-platform-gateway-jwks-ingress" && old.Namespace == "os-framework" && security.IsCallerJWTManagedNP(old)
	if (!(old.Labels[catalog.OwnerLabel] == "Helm" && (bootstrap || hook)) && !headscale && !jwks) || len(old.OwnerReferences) != 0 || old.UID == "" || !old.DeletionTimestamp.IsZero() {
		return nil
	}
	return r.deleteAfterReplacement(ctx, reader, old, desired)
}

func (r *NetworkPolicyReconciler) deleteAfterReplacement(ctx context.Context, reader client.Reader, old, desired *netv1.NetworkPolicy) error {
	var replacement netv1.NetworkPolicy
	if err := reader.Get(ctx, client.ObjectKeyFromObject(desired), &replacement); err != nil {
		return err
	}
	if old.UID == "" || old.ResourceVersion == "" || replacement.UID == "" || replacement.DeletionTimestamp != nil || replacement.Labels[catalog.OwnerLabel] != catalog.Owner ||
		len(replacement.OwnerReferences) != 0 || replacement.Annotations["meta.helm.sh/release-name"] != "" ||
		!equality.Semantic.DeepEqual(replacement.Spec, desired.Spec) {
		return fmt.Errorf("replacement for %s is pending", client.ObjectKeyFromObject(old))
	}
	return client.IgnoreNotFound(r.Delete(ctx, old, client.Preconditions{UID: &old.UID, ResourceVersion: &old.ResourceVersion}))
}
