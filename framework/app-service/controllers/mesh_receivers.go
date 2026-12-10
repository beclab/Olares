package controllers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SyncMeshReceivers reconciles transport from installed entrances and the
// platform's login contracts. A route or hostname is never a policy owner.
func (r *NetworkPolicyReconciler) SyncMeshReceivers(ctx context.Context, c client.Client) error {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	var services core.ServiceList
	if err := c.List(ctx, &services); err != nil {
		return err
	}
	var apps app.ApplicationList
	if err := c.List(ctx, &apps); err != nil && !meta.IsNoMatchError(err) && !apierrors.IsNotFound(err) {
		return err
	}
	var namespaces core.NamespaceList
	if err := c.List(ctx, &namespaces); err != nil {
		return err
	}
	var policies netv1.NetworkPolicyList
	if err := c.List(ctx, &policies, client.MatchingLabels{catalog.OwnerLabel: catalog.Owner, catalog.ComponentLabel: catalog.ReceiverComponent}); err != nil {
		return err
	}
	desired, result := desiredMeshReceivers(ctx, c, &namespaces, &services, &apps, r.RetireTenantProxy)
	for i := range policies.Items {
		live := &policies.Items[i]
		key := client.ObjectKeyFromObject(live)
		want := desired[key]
		delete(desired, key)
		owner := metav1.GetControllerOf(live)
		if owner == nil || owner.APIVersion != "v1" || owner.Kind != "Service" || len(live.OwnerReferences) != 1 || live.Annotations["meta.helm.sh/release-name"] != "" {
			result = errors.Join(result, fmt.Errorf("unexpected mesh receiver owner at %s", key))
			continue
		}
		if want == nil || !reflect.DeepEqual(want.OwnerReferences, live.OwnerReferences) {
			result = errors.Join(result, client.IgnoreNotFound(c.Delete(ctx, live, client.Preconditions{UID: &live.UID, ResourceVersion: &live.ResourceVersion})))
			continue
		}
		if live.DeletionTimestamp == nil && (!equality.Semantic.DeepEqual(live.Spec, want.Spec) || !maps.Equal(live.Labels, want.Labels)) {
			live.Spec = want.Spec
			live.Labels = want.Labels
			result = errors.Join(result, c.Update(ctx, live))
		}
	}
	for _, p := range desired {
		result = errors.Join(result, c.Create(ctx, p))
	}
	return result
}

func desiredMeshReceivers(ctx context.Context, reader client.Reader, namespaces *core.NamespaceList, services *core.ServiceList, apps *app.ApplicationList, retireTenantProxy bool) (map[client.ObjectKey]*netv1.NetworkPolicy, error) {
	sharedNamespaces := map[string]string{}
	registered := make(map[string]*core.Namespace, len(namespaces.Items))
	for i := range namespaces.Items {
		ns := &namespaces.Items[i]
		if ns.DeletionTimestamp == nil {
			registered[ns.Name] = ns
			sharedNamespaces[ns.Name] = gateway.SharedReceiverApplication(ns)
		}
	}
	index := map[client.ObjectKey]*core.Service{}
	type sharedKey struct{ application, service string }
	sharedServices := map[sharedKey]*core.Service{}
	for i := range services.Items {
		s := &services.Items[i]
		if _, exists := registered[s.Namespace]; exists && s.DeletionTimestamp == nil {
			index[client.ObjectKeyFromObject(s)] = s
			if owner := sharedNamespaces[s.Namespace]; owner != "" {
				key := sharedKey{owner, s.Name}
				if _, exists := sharedServices[key]; exists {
					sharedServices[key] = nil
				} else {
					sharedServices[key] = s
				}
			}
		}
	}
	desired := map[client.ObjectKey]*netv1.NetworkPolicy{}
	add := func(p *netv1.NetworkPolicy) {
		if p != nil {
			p.Labels[catalog.PolicyClassLabel] = catalog.ReceiverComponent
			desired[client.ObjectKeyFromObject(p)] = p
		}
	}
	// Multiple hosts and entrances can share the same receiver.
	type entryKey struct {
		service client.ObjectKey
		port    int32
	}
	seen := map[entryKey]bool{}
	var result error
	addEntry := func(svc *core.Service, port int32) {
		key := entryKey{client.ObjectKeyFromObject(svc), port}
		if seen[key] {
			return
		}
		seen[key] = true
		p, err := gateway.EntryReceiver(ctx, reader, svc, port)
		if err != nil {
			result = errors.Join(result, fmt.Errorf("read receiver %s port %d: %w", key.service, port, err))
			return
		}
		add(p)
	}
	auth := index[client.ObjectKey{Namespace: "os-framework", Name: "authelia-backend"}]
	add(catalog.EntryVerifyReceiver(index[client.ObjectKey{Namespace: frameworkmesh.Namespace, Name: frameworkmesh.EntryVerify}]))
	for key, svc := range index {
		if !retireTenantProxy && catalog.IsTenantAuthProxy(svc) {
			addEntry(svc, 9091)
			if auth != nil {
				add(catalog.AuthReceiver(auth, svc.Namespace))
			}
		}
		if strings.HasPrefix(key.Namespace, "user-space-") {
			if key.Name == "authelia-backend-svc" {
				if direct, _ := catalog.DirectTenantAuthAlias(svc); direct {
					add(catalog.DirectLoginReceiver(auth, registered[key.Namespace]))
				}
			}
			for _, entry := range gateway.SystemPlaneServices {
				if entry.Service == key.Name {
					addEntry(svc, entry.Port)
				}
			}
		}
	}
	for i := range apps.Items {
		a := &apps.Items[i]
		if a.DeletionTimestamp != nil || !gateway.IsOptedIn(a) || a.Spec.Name == "" || a.Spec.Owner == "" {
			continue
		}
		ns := a.Spec.Namespace
		namespace, exists := registered[ns]
		if !exists {
			continue
		}
		// Tenant system charts share user-space. Other charts can install in
		// a custom namespace with the installer's recorded application and owner.
		if strings.HasPrefix(ns, "user-space-") || strings.HasPrefix(ns, "user-system-") {
			if ns != "user-space-"+a.Spec.Owner && ns != "user-system-"+a.Spec.Owner {
				continue
			}
		} else if namespace.Labels[constants.ApplicationNameLabel] != a.Spec.Name || namespace.Labels[constants.ApplicationInstallUserLabel] != a.Spec.Owner {
			continue
		}
		for _, sets := range []struct {
			entries []app.Entrance
			shared  bool
		}{{a.Spec.Entrances, false}, {a.Spec.SharedEntrances, true}} {
			for _, entry := range sets.entries {
				s := index[client.ObjectKey{Namespace: ns, Name: entry.Host}]
				if s == nil && sets.shared {
					s = sharedServices[sharedKey{a.Spec.Name, entry.Host}]
				}
				if s != nil && entry.Name != "" {
					addEntry(s, gateway.EntranceServicePort(s, entry.Port))
				}
			}
		}
	}
	return desired, result
}
