package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var ErrTenantPending = errors.New("waiting for tenant network isolation")

const (
	RuntimeTenant = "access.olares.io/runtime-tenant"
	TenantUID     = "access.olares.io/owner-uid"
	entryEnabled  = "gateway.olares.io/entry-enabled"
)

// EnrollTenant registers the verified user space before its first workload.
func EnrollTenant(ctx context.Context, c client.Client, user *iam.User, creator string, pin types.UID) error {
	var owner iam.User
	if err := c.Get(ctx, client.ObjectKey{Name: user.Name}, &owner); err != nil {
		return err
	}
	if pin == "" || owner.UID == "" || owner.UID != user.UID || owner.DeletionTimestamp != nil || creator == "" {
		return errors.New("tenant identity changed")
	}
	var control, ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: Control}, &control); err != nil {
		return err
	}
	if control.UID != pin || control.DeletionTimestamp != nil {
		return errors.New("traffic installation changed")
	}
	if err := c.Get(ctx, client.ObjectKey{Name: "user-space-" + owner.Name}, &ns); err != nil {
		return err
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels[security.NamespaceOwnerLabel] != owner.Name || ns.Labels[security.NamespaceTypeLabel] != security.UserSpace || ns.Annotations["access.olares.io/network-role"] != "" {
		return errors.New("unverified tenant namespace")
	}
	bound := ns.Annotations[Installation] == string(pin) && ns.Labels[network.ScopeLabel] == string(ns.UID)
	if ns.Annotations[RuntimeTenant] == "" && bound {
		var receipt core.ConfigMap
		if err := c.Get(ctx, client.ObjectKey{Namespace: Control, Name: "entry-" + ns.Name}, &receipt); err != nil {
			return err
		}
		if receipt.UID != "" && receipt.DeletionTimestamp == nil && receipt.Annotations[Installation] == string(pin) && receipt.Annotations[TenantUID] == string(owner.UID) && receipt.Annotations["access.olares.io/namespace-uid"] == string(ns.UID) && ns.Labels[entryEnabled] == "true" {
			return nil
		}
		return errors.New("installer registration changed")
	}
	if ns.Annotations[RuntimeTenant] != string(pin) || ns.Annotations[TenantUID] != string(owner.UID) || ns.Annotations["bytetrade.io/creator"] != creator || !bound && (ns.Annotations[Installation] != "" || ns.Labels[network.ScopeLabel] != "") {
		return errors.New("refusing to adopt tenant namespace")
	}
	var policies net.NetworkPolicyList
	if err := c.List(ctx, &policies, client.InNamespace(ns.Name)); err != nil {
		return err
	}
	if err := routecontrol.BindTenant(ctx, c, &ns, owner.UID, pin); err != nil {
		return err
	}
	plan := Inventory{UID: ns.UID, Owner: owner.Name, State: network.Complete}
	for _, name := range []string{"os-gateway", "os-framework"} {
		var peer core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &peer); err != nil {
			return err
		}
		if peer.UID == "" || peer.DeletionTimestamp != nil || peer.Annotations[Installation] != string(pin) || peer.Labels[network.ScopeLabel] != string(peer.UID) {
			return fmt.Errorf("unverified peer %s", name)
		}
		plan.Dependencies = append(plan.Dependencies, Source{Namespace: name, UID: peer.UID})
	}
	plan.Dependencies = append(plan.Dependencies, Source{Namespace: ns.Name, Owner: owner.Name, UID: ns.UID})
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	var record core.ConfigMap
	key := client.ObjectKey{Namespace: Control, Name: prefix + ns.Name}
	ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}
	err = c.Get(ctx, key, &record)
	if apierrors.IsNotFound(err) && !bound {
		record = core.ConfigMap{ObjectMeta: meta.ObjectMeta{Namespace: Control, Name: key.Name, OwnerReferences: []meta.OwnerReference{ref}, Labels: map[string]string{RuntimeTenant: string(pin)}, Annotations: map[string]string{Installation: string(pin), TenantUID: string(owner.UID)}}, Data: map[string]string{"inventory": string(data)}}
		err = c.Create(ctx, &record)
	}
	if err != nil {
		return err
	}
	if record.UID == "" || record.ResourceVersion == "" || record.DeletionTimestamp != nil || record.Labels[RuntimeTenant] != string(pin) || record.Annotations[Installation] != string(pin) || record.Annotations[TenantUID] != string(owner.UID) || len(record.OwnerReferences) != 1 || record.OwnerReferences[0] != ref || len(record.Data) != 1 || len(record.BinaryData) != 0 {
		return errors.New("tenant inventory changed")
	}
	if record.Data["inventory"] != string(data) {
		// A previously registered tenant may still have the explicit baseline.
		// Compare every field and reject any extra service or different peer.
		old, err := parse(&record)
		if old.LegacyBaseline {
			old.LegacyBaseline = false
		} else {
			for j := range plan.Dependencies {
				src := &plan.Dependencies[j]
				src.Services = network.BaselineServices(ns.Name, src.Namespace)
			}
		}
		if err != nil || !reflect.DeepEqual(old, plan) {
			return errors.New("tenant inventory changed")
		}
	}
	if !bound {
		ns.Annotations[Installation] = string(pin)
		ns.Labels[network.ScopeLabel] = string(ns.UID)
		if err := c.Update(ctx, &ns); err != nil {
			return err
		}
	}
	isolated := false
	for i := range policies.Items {
		p := &policies.Items[i]
		if p.DeletionTimestamp != nil || p.Labels[network.ManagedBy] != network.Executor || p.Labels[network.ScopeLabel] != string(ns.UID) || p.Annotations[Installation] != string(pin) || p.Annotations["access.olares.io/network-revision"] != networkRevision(&record) || p.Annotations["access.olares.io/network-count"] != strconv.Itoa(len(policies.Items)) {
			return ErrTenantPending
		}
		if p.Name == "others-np" {
			isolated = len(p.Spec.Ingress) == 0 && slices.Equal(p.Spec.PolicyTypes, []net.PolicyType{net.PolicyTypeIngress}) && len(p.Spec.PodSelector.MatchLabels)+len(p.Spec.PodSelector.MatchExpressions) == 0
		}
	}
	if !isolated || policies.Continue != "" || policies.RemainingItemCount != nil && *policies.RemainingItemCount != 0 {
		return ErrTenantPending
	}
	if ns.Labels[entryEnabled] != "true" {
		ns.Labels[entryEnabled] = "true"
		return c.Update(ctx, &ns)
	}
	return nil
}

// Read the cached control inventory, never tenant-supplied policy specs.
// Each source is independently rebound to a live namespace before compilation.
func (c *Controller) meshTenants(ctx context.Context) (map[string]projection.Tenant, error) {
	out := map[string]projection.Tenant{}
	err := c.runtimeTenants(ctx, func(name, owner string, tenant projection.Tenant) {
		out[name] = tenant
	})
	if err != nil || c.reader == nil {
		return out, err
	}
	for name, uid := range c.release.namespaces {
		owner := ownerOf(name)
		if owner == "" || out[name].UID != "" {
			continue
		}
		user, current, err := registeredTenant(ctx, c.reader, owner, c.Installation)
		if gone(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if current == uid {
			out[name] = projection.Tenant{UID: uid, Role: user.Annotations[users.UserAnnotationOwnerRole]}
		}
	}
	return out, nil
}

func (c *Controller) runtimeTenants(ctx context.Context, visit func(string, string, projection.Tenant)) error {
	var records core.ConfigMapList
	if err := c.List(ctx, &records, client.InNamespace(Control), client.MatchingLabels{RuntimeTenant: string(c.Installation)}); err != nil {
		return access.InventoryError("tenant registrations", err)
	}
	for i := range records.Items {
		r := &records.Items[i]
		if r.DeletionTimestamp != nil || !strings.HasPrefix(r.Name, prefix+"user-space-") {
			continue
		}
		v, err := parse(r)
		if err != nil {
			return err
		}
		name := "user-space-" + v.Owner
		if r.Name != prefix+name || v.Owner == "" || v.State != network.Complete || r.Annotations[Installation] != string(c.Installation) || r.Annotations[TenantUID] == "" || len(r.OwnerReferences) != 1 || r.OwnerReferences[0] != (meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: name, UID: v.UID}) {
			return errors.New("invalid runtime registration")
		}
		var space core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &space); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		if space.UID != v.UID || space.DeletionTimestamp != nil || space.Annotations[RuntimeTenant] != string(c.Installation) || space.Annotations[TenantUID] != r.Annotations[TenantUID] || space.Labels[entryEnabled] != "true" {
			continue
		}
		tenant := projection.Tenant{UID: space.UID}
		if c.reader != nil {
			var user iam.User
			if err := c.reader.Get(ctx, client.ObjectKey{Name: v.Owner}, &user); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return err
			}
			if string(user.UID) != r.Annotations[TenantUID] || user.DeletionTimestamp != nil {
				continue
			}
			tenant.Role = user.Annotations[users.UserAnnotationOwnerRole]
		}
		visit(name, v.Owner, tenant)
	}
	return nil
}

// credentialRequesters maps the namespace of every application that declares
// saved credentials. Only app-service can write that declaration.
func (c *Controller) credentialRequesters(ctx context.Context) (map[string]*app.Application, error) {
	var list app.ApplicationList
	if err := c.List(ctx, &list); err != nil {
		return nil, err
	}
	out := map[string]*app.Application{}
	for i := range list.Items {
		a := &list.Items[i]
		if a.DeletionTimestamp == nil && a.Spec.Credentials != nil && len(a.Spec.Credentials.Requests) > 0 {
			out[a.Spec.Namespace] = a
		}
	}
	return out, nil
}

func (c *Controller) runtimeSources(ctx context.Context, inv *Inventory, target string) error {
	if err := c.runtimeTenants(ctx, func(name, owner string, tenant projection.Tenant) {
		inv.Dependencies = append(inv.Dependencies, Source{name, owner, tenant.UID, network.BaselineServices(target, name)})
	}); err != nil {
		return err
	}
	if target == "os-network" {
		return nil
	}
	var requesters map[string]*app.Application
	if target == "os-protected" {
		if c.reader == nil {
			return nil
		}
		var err error
		if requesters, err = c.credentialRequesters(ctx); err != nil || len(requesters) == 0 {
			return err
		}
	}
	var workloads core.ConfigMapList
	if err := c.List(ctx, &workloads, client.InNamespace(Control), client.HasLabels{workloadKey}); err != nil {
		return err
	}
	for i := range workloads.Items {
		record := &workloads.Items[i]
		if record.DeletionTimestamp != nil || !strings.HasPrefix(record.Name, prefix) {
			continue
		}
		v, err := parse(record)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(record.Name, prefix)
		if v.Workload == "" || v.Owner == "" || record.Annotations[Installation] != string(c.Installation) || record.Labels[workloadKey] != string(v.Workload) ||
			len(record.OwnerReferences) != 1 || record.OwnerReferences[0] != (meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: name, UID: v.UID}) {
			return errors.New("invalid workload registration")
		}
		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		if ns.UID != v.UID || ns.DeletionTimestamp != nil || ns.Labels[network.ScopeLabel] != string(ns.UID) || ns.Annotations[Installation] != string(c.Installation) || ns.Labels[security.NamespaceOwnerLabel] != v.Owner {
			continue
		}
		var grants []string
		switch target {
		case "os-mesh", "os-gateway":
			if target == "os-mesh" {
				grants = []string{"mesh-control"}
			} else {
				grants = []string{"mesh-inbound"}
			}
		case "os-framework":
			if ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue {
				grants = []string{"allow-shared-observer"}
				if v.State == network.Complete && network.SharedProviderCaller(&ns) {
					grants = append(grants, "mesh-inbound")
				}
			}
		case "os-platform":
			if name == "user-system-"+v.Owner {
				grants = []string{"jfsnotify-kvrocks"}
			}
		case "os-protected":
			if a := requesters[name]; a != nil && a.Spec.Name == ns.Labels[constants.ApplicationNameLabel] && a.Spec.Credentials.Owner == v.Owner {
				grants = []string{"integration-app"}
				if ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue {
					grants = []string{"integration-shared"}
				}
			}
		}
		if len(grants) > 0 {
			// After leader election the local cache is cold. Validate the
			// generation before retaining a previously installed transport.
			if pin, _ := c.status.verified.Load(name); pin != (workloadPin{v.UID, v.Workload}) {
				if c.reader == nil {
					continue
				}
				in := network.Inputs{Target: network.Binding{Namespace: &ns, UID: v.UID, Owner: v.Owner}}
				if err := c.workload(ctx, record, &in, v.Workload); err != nil {
					if gone(err) {
						continue
					}
					return err
				}
			}
			inv.Dependencies = append(inv.Dependencies, Source{name, v.Owner, v.UID, grants})
		}
	}
	return nil
}
