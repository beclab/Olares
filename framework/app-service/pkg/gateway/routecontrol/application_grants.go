package routecontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	strict "sigs.k8s.io/json"
)

// PendingReceivers identifies verified shared backends still missing RBAC.
// It is a retry hint, never the authority for creating a RoleBinding.
type PendingReceivers map[string]types.UID

func (PendingReceivers) Error() string { return "waiting for shared receiver permission" }

const backendGrantPrefix = "entry-backend-"

func matchesTenant(ns *core.Namespace, uid types.UID) bool {
	pinned := ns.Labels[security.TenantUID]
	return pinned == "" || pinned == string(uid)
}

func jwksSpec(ns string) map[string]any {
	return map[string]any{
		"from": []any{map[string]any{"group": securityPolicyGVK.Group, "kind": "SecurityPolicy", "namespace": ns}},
		"to":   []any{map[string]any{"group": "", "kind": "Service", "name": CallerJWTJWKSServiceName}},
	}
}

// Only admission writes these grants. A shared subchart also needs a grant
// in its own namespace for the exact referenced Service.
func sharedTarget(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, source *core.Namespace, b *EntryBinding, pin types.UID, issue bool) error {
	i, err := installedApp(ctx, c, source)
	if err != nil {
		return err
	}
	if i.app.Spec.Owner != b.Owner || b.CreatorUID != "" || !matchesTenant(source, b.OwnerUID) {
		return fmt.Errorf("unregistered shared application")
	}
	svc, err := sharedRegistration(ctx, c, r, &i.app)
	if err != nil {
		return err
	}
	if err = i.primary(ctx, c); err != nil {
		return err
	}
	target := source
	u := r.Spec.Upstream
	if u.ServiceNamespace != "" && u.ServiceNamespace != source.Name {
		target = &core.Namespace{}
		if err = c.Get(ctx, client.ObjectKey{Name: u.ServiceNamespace}, target); err != nil {
			return err
		}
	}
	if !sharedNamespace(target) || i.release(target) == "" || target.UID == "" || target.DeletionTimestamp != nil {
		return fmt.Errorf("invalid shared namespace")
	}
	// Only repair policy on a verified release. Re-read it on the next pass
	// before accepting any endpoint. The route writer never mutates namespaces.
	want := target.DeepCopy()
	mesh.SecureSharedNamespace(want)
	if !maps.Equal(want.Annotations, target.Annotations) {
		if issue {
			if err := ensureSharedNamespaceLinkerdInject(ctx, c, target.Name, true); err != nil {
				return err
			}
		}
		return fmt.Errorf("waiting for shared namespace policy")
	}
	if !routeNetworkReady(ctx, c, r) {
		return fmt.Errorf("unverified shared transport")
	}
	if !issue || target != source {
		if err = checkedTransport(ctx, c, target, pin); err != nil {
			return err
		}
	}
	b.Backend, err = i.backend(ctx, c, target, svc, r)
	if err != nil {
		return err
	}
	b.ServiceUID = svc.UID
	if target != source {
		key := client.ObjectKey{Namespace: target.Name, Name: backendGrantPrefix + string(r.UID)}
		spec := entryServiceGrant(source.Name, svc.Name)
		var grant *unstructured.Unstructured
		if issue {
			grant, err = boundReceiverGrant(ctx, c, source, *b, pin, key.Namespace, key.Name, spec)
			if apierrors.IsForbidden(err) {
				return PendingReceivers{target.Name: target.UID}
			}
		} else {
			grant, err = readGrant(ctx, c, source, *b, pin, key, spec)
		}
		if err != nil {
			return err
		}
		b.UpstreamGrantUID = grant.GetUID()
	}
	return nil
}

func readGrant(ctx context.Context, c client.Reader, ns *core.Namespace, owner EntryBinding, pin types.UID, key client.ObjectKey, spec map[string]any) (*unstructured.Unstructured, error) {
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	if err := c.Get(ctx, key, grant); err != nil {
		return nil, err
	}
	return checkReceiverGrant(grant, ns, owner, pin, spec)
}

func verifySharedEntry(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, pin types.UID) error {
	var control, ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control); err != nil {
		return err
	}
	if control.UID != pin || control.DeletionTimestamp != nil {
		return fmt.Errorf("shared gateway installation changed")
	}
	if err := c.Get(ctx, client.ObjectKey{Name: r.Namespace}, &ns); err != nil {
		return err
	}
	owner, err := entryOwner(ctx, c, ns.Labels[security.NamespaceOwnerLabel])
	if err != nil {
		return err
	}
	g, err := readGrant(ctx, c, &ns, owner, pin, client.ObjectKey{Namespace: CallerJWTJWKSServiceNamespace, Name: "entry-jwks-" + ns.Name}, jwksSpec(ns.Name))
	if err != nil {
		return err
	}
	var b EntryBinding
	raw := g.GetAnnotations()[access.Group+"/"+string(r.UID)]
	if issues, e := strict.UnmarshalStrict([]byte(raw), &b); e != nil || len(issues) > 0 || ns.Labels[entryNamespaceLabel] != "true" {
		return fmt.Errorf("invalid shared enrollment")
	}
	owner.Registry = r.Name
	owner.NamespaceUID, owner.Generation, owner.GrantUID = ns.UID, r.Generation, g.GetUID()
	if err = sharedTarget(ctx, c, r, &ns, &owner, pin, false); err != nil {
		return err
	}
	if !reflect.DeepEqual(owner, b) {
		return fmt.Errorf("changed shared receiver")
	}
	return b.Backend.Listener.Ready(ctx, c, pin)
}

func enrollApplications(ctx context.Context, base client.Client, ns *core.Namespace, owner EntryBinding, pin, auth types.UID, previous access.EntryRoutes, listeners map[types.UID]network.Entrance) (access.EntryRoutes, error) {
	c := observeEntry(base)
	var routes srr.SharedRouteRegistryList
	if err := c.List(ctx, &routes, client.InNamespace(ns.Name)); err != nil {
		return nil, err
	}
	if routes.Continue != "" {
		return nil, fmt.Errorf("incomplete application routes")
	}
	ids := access.EntryRoutes{}
	web, shared := map[types.UID]EntryBinding{}, map[types.UID]EntryBinding{}
	if len(routes.Items) > 0 {
		if err := checkedTransport(ctx, c, ns, pin); err != nil {
			return nil, err
		}
	}
	for j := range routes.Items {
		r := &routes.Items[j]
		if r.UID == "" {
			continue
		}
		if previous[r.Name] == r.UID {
			ids[r.Name] = r.UID
		}
		if r.DeletionTimestamp != nil || r.Spec.RouteMode != srr.RouteModeGateway || r.Generation <= 0 {
			continue
		}
		b := owner
		b.Registry = r.Name
		b.NamespaceUID, b.Generation = ns.UID, r.Generation
		switch r.Spec.EntranceClass {
		case srr.EntranceClassApplication:
			if !strings.HasPrefix(r.Name, "app-") || !routeNetworkReady(ctx, c, r) {
				continue
			}
			uid, err := routeReceiver(ctx, c, r, ns, &b)
			if err != nil {
				klog.ErrorS(err, "Application entry pending", "namespace", ns.Name, "route", r.Name)
				continue
			}
			b.ServiceUID, b.AuthUID = uid, auth
			web[r.UID] = b
		case srr.EntranceClassShared:
			if err := sharedTarget(ctx, c, r, ns, &b, pin, true); err != nil {
				if pending, ok := err.(PendingReceivers); ok {
					if c.receivers == nil {
						c.receivers = PendingReceivers{}
					}
					maps.Copy(c.receivers, pending)
					continue
				}
				klog.ErrorS(err, "Shared entry pending", "namespace", ns.Name, "route", r.Name)
				continue
			}
			shared[r.UID] = b
		default:
			continue
		}
		ids[r.Name] = r.UID
	}
	if c.err != nil {
		return nil, c.err
	}
	if len(web)+len(shared) > 0 && ns.Labels[entryNamespaceLabel] != "true" {
		ns.Labels[entryNamespaceLabel] = "true"
		if err := c.Update(ctx, ns); err != nil {
			return nil, err
		}
	}
	if err := syncApplicationGrant(ctx, c, ns, owner, pin, "entry-auth-"+ns.Name, entryGrantSpec(ns.Name), web); err != nil {
		return nil, err
	}
	if err := syncApplicationGrant(ctx, c, ns, owner, pin, "entry-jwks-"+ns.Name, jwksSpec(ns.Name), shared); err != nil {
		return nil, err
	}
	if listeners != nil {
		for _, bindings := range []map[types.UID]EntryBinding{web, shared} {
			for uid, b := range bindings {
				listeners[uid] = b.Backend.Listener
			}
		}
	}
	return ids, nil
}

// A grant is shared by all valid registries of one class. Only its receiver
// may retire it, and only with the exact installation and tenant pins.
func syncApplicationGrant(ctx context.Context, c client.Client, ns *core.Namespace, owner EntryBinding, pin types.UID, name string, spec map[string]any, bindings map[types.UID]EntryBinding) error {
	if len(bindings) == 0 {
		g, err := readGrant(ctx, c, ns, owner, pin, client.ObjectKey{Namespace: authNamespace, Name: name}, spec)
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		return retireGrant(ctx, c, g)
	}
	g, err := boundReceiverGrant(ctx, c, ns, owner, pin, authNamespace, name, spec)
	if err != nil {
		return err
	}
	return writeBindings(ctx, c, g, bindings)
}

func retireGrant(ctx context.Context, c client.Client, g *unstructured.Unstructured) error {
	uid, rv := g.GetUID(), g.GetResourceVersion()
	if uid == "" || rv == "" {
		return fmt.Errorf("unversioned application grant")
	}
	return client.IgnoreNotFound(c.Delete(ctx, g, client.Preconditions{UID: &uid, ResourceVersion: &rv}))
}

// PruneSharedGrants runs only with an existing receiver RoleBinding. The
// protected JWKS enrollment is the receipt for a cross-namespace service.
// Sweep even after a restart between creating a grant and writing its receipt.
func PruneSharedGrants(ctx context.Context, c client.Client, target string, pin types.UID, active bool) error {
	var grants unstructured.UnstructuredList
	grants.SetGroupVersionKind(referenceGrantGVK.GroupVersion().WithKind("ReferenceGrantList"))
	if err := c.List(ctx, &grants, client.InNamespace(target), client.MatchingLabels{access.Group + "/entry-backend": "true"}); err != nil {
		return err
	}
	if grants.GetContinue() != "" || pin == "" {
		return fmt.Errorf("incomplete shared grant inventory")
	}
	for j := range grants.Items {
		g := &grants.Items[j]
		refs := g.GetOwnerReferences()
		id, ok := strings.CutPrefix(g.GetName(), backendGrantPrefix)
		if !ok || id == "" || len(refs) != 1 || refs[0].Name == "" || refs[0].UID == "" || g.GetNamespace() != target {
			continue
		}
		var ns core.Namespace
		ns.Name, ns.UID = refs[0].Name, refs[0].UID
		tenant := EntryBinding{OwnerUID: types.UID(g.GetAnnotations()[entryOwnerKey])}
		to, _, _ := unstructured.NestedSlice(g.Object, "spec", "to")
		if len(to) != 1 || tenant.OwnerUID == "" {
			continue
		}
		dest, _ := to[0].(map[string]any)
		service, _ := dest["name"].(string)
		if _, err := checkReceiverGrant(g, &ns, tenant, pin, entryServiceGrant(ns.Name, service)); err != nil || service == "" {
			continue
		}
		if active {
			receipt, err := readGrant(ctx, c, &ns, tenant, pin, client.ObjectKey{Namespace: authNamespace, Name: "entry-jwks-" + ns.Name}, jwksSpec(ns.Name))
			if err != nil && !apierrors.IsNotFound(err) {
				return err
			}
			if err == nil {
				var b EntryBinding
				if json.Unmarshal([]byte(receipt.GetAnnotations()[access.Group+"/"+id]), &b) == nil && b.UpstreamGrantUID == g.GetUID() && b.GrantUID == receipt.GetUID() && b.NamespaceUID == ns.UID {
					continue
				}
			}
		}
		if err := retireGrant(ctx, c, g); err != nil {
			return err
		}
	}
	return nil
}

func writeBindings(ctx context.Context, c client.Client, g *unstructured.Unstructured, bindings map[types.UID]EntryBinding) error {
	prior := g.GetAnnotations()
	next := maps.Clone(prior)
	for k := range prior {
		if strings.HasPrefix(k, access.Group+"/") && k != access.InstallationKey && k != entryOwnerKey {
			delete(next, k)
		}
	}
	for uid, b := range bindings {
		b.GrantUID = g.GetUID()
		key := access.Group + "/" + string(uid)
		data, err := json.Marshal(b)
		if err != nil {
			return err
		}
		next[key] = string(data)
	}
	if maps.Equal(next, prior) {
		return nil
	}
	g.SetAnnotations(next)
	return c.Update(ctx, g)
}
