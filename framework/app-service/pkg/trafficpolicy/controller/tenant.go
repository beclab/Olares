package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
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

// EnrollTenant runs before launching workloads. Only a new space stamped by
// the user controller may bypass the installer's legacy-policy review.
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
	if !bound && len(policies.Items) != 0 {
		return errors.New("tenant has unreviewed policies")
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
		plan.Dependencies = append(plan.Dependencies, Source{name, "", peer.UID, []string{"mesh-inbound"}})
	}
	plan.Dependencies = append(plan.Dependencies, Source{ns.Name, owner.Name, ns.UID, []string{"mesh-inbound"}})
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
	if record.UID == "" || record.ResourceVersion == "" || record.DeletionTimestamp != nil || record.Labels[RuntimeTenant] != string(pin) || record.Annotations[Installation] != string(pin) || record.Annotations[TenantUID] != string(owner.UID) || len(record.OwnerReferences) != 1 || record.OwnerReferences[0] != ref || record.Data["inventory"] != string(data) {
		return errors.New("tenant inventory changed")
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
		if p.DeletionTimestamp != nil || p.Labels[network.ManagedBy] != network.Executor || p.Labels[network.ScopeLabel] != string(ns.UID) || p.Annotations[Installation] != string(pin) || p.Annotations["access.olares.io/network-revision"] != string(record.UID)+"/"+record.ResourceVersion || p.Annotations["access.olares.io/network-count"] != strconv.Itoa(len(policies.Items)) {
			return ErrTenantPending
		}
		if p.Name == "others-np" {
			isolated = len(p.Spec.Ingress) == 0 && slices.Equal(p.Spec.PolicyTypes, []net.PolicyType{net.PolicyTypeIngress}) && len(p.Spec.PodSelector.MatchLabels)+len(p.Spec.PodSelector.MatchExpressions) == 0
		}
	}
	if !isolated || policies.Continue != "" {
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
func (c *Controller) runtimeSources(ctx context.Context, inv *Inventory) error {
	var records core.ConfigMapList
	if err := c.List(ctx, &records, client.InNamespace(Control), client.MatchingLabels{RuntimeTenant: string(c.Installation)}); err != nil {
		return err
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
		inv.Dependencies = append(inv.Dependencies, Source{name, v.Owner, v.UID, []string{"integration-bfl", "infisical-desktop"}})
	}
	return nil
}
