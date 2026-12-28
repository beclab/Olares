// Package controller publishes network baselines only for explicitly enrolled namespaces.
package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	Control      = "os-app-access"
	Installation = "access.olares.io/network-installation"
	prefix       = "network-"
)

// Inventory lives in the controller namespace. It carries references, never live policy specs.
type Inventory struct {
	Previous                 map[string]string
	Withdrawn                []types.UID
	UID                      types.UID
	Owner                    string
	State                    network.State
	Dependencies             []Source
	Internal                 []network.AppPort
	WebhookHosts, ProbeHosts []netip.Addr
	Wizard                   *network.Bootstrap
}

type Source struct {
	Namespace, Owner string
	UID              types.UID
	Services         []string
}

type Controller struct {
	enroll     func(context.Context, network.Binding) error
	activation func(context.Context, network.Inputs, bool) (bool, error)
	stage      func(context.Context, *core.ConfigMap) error
	client.Client
	Live                  client.Reader
	Installation, Account types.UID
	status                readiness
}

func (c *Controller) bind(ctx context.Context, name string, uid types.UID, owner string) (network.Binding, error) {
	var ns core.Namespace
	err := c.Live.Get(ctx, client.ObjectKey{Name: name}, &ns)
	if err != nil {
		return network.Binding{}, err
	}
	if uid == "" || ns.UID != uid || ns.Labels[network.ScopeLabel] != string(uid) || ns.Annotations[Installation] != string(c.Installation) || ns.DeletionTimestamp != nil {
		return network.Binding{}, fmt.Errorf("unverified network enrollment for %s", name)
	}
	return network.Binding{Namespace: &ns, UID: uid, Owner: owner}, nil
}

func (c *Controller) identity(ctx context.Context) error {
	var control core.Namespace
	var sa core.ServiceAccount
	if err := c.Live.Get(ctx, client.ObjectKey{Name: Control}, &control); err != nil {
		return err
	}
	if control.DeletionTimestamp != nil || control.UID != c.Installation || c.Installation == "" {
		return errors.New("network installation changed")
	}
	if err := c.Live.Get(ctx, client.ObjectKey{Namespace: Control, Name: network.Executor}, &sa); err != nil {
		return err
	}
	if sa.DeletionTimestamp != nil || sa.UID != c.Account || c.Account == "" || sa.Annotations[Installation] != string(c.Installation) {
		return errors.New("network writer changed")
	}
	return nil
}

func parse(cm *core.ConfigMap) (Inventory, error) {
	var inv Inventory
	d := json.NewDecoder(strings.NewReader(cm.Data["inventory"]))
	d.DisallowUnknownFields()
	if cm.DeletionTimestamp != nil || cm.UID == "" || cm.ResourceVersion == "" || !json.Valid([]byte(cm.Data["inventory"])) || d.Decode(&inv) != nil || inv.UID == "" {
		return inv, errors.New("invalid network inventory")
	}
	return inv, nil
}

func (c *Controller) Reconcile(ctx context.Context, req reconcile.Request) (result reconcile.Result, err error) {
	key := req.NamespacedName
	if key.Namespace == Control && c.stage != nil && strings.HasPrefix(key.Name, routecontrol.PrivatePrefix) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var cm core.ConfigMap
		if err = c.Live.Get(ctx, key, &cm); err != nil {
			return result, client.IgnoreNotFound(err)
		}
		if err = c.identity(ctx); err != nil {
			return result, err
		}
		if err = c.stage(ctx, &cm); err != nil {
			log.FromContext(ctx).V(1).Info("Shared entry pending", "receipt", key.Name, "reason", fmt.Sprintf("%T", err))
			return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
		}
		return reconcile.Result{RequeueAfter: 20 * time.Second}, nil
	}
	if key.Namespace != Control || !strings.HasPrefix(key.Name, prefix) {
		return result, nil
	}
	name := strings.TrimPrefix(key.Name, prefix)
	tracked := false
	defer func() {
		if tracked {
			c.status.record(name, err == nil)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cm core.ConfigMap
	if err = c.Live.Get(ctx, key, &cm); err != nil {
		if apierrors.IsNotFound(err) && strings.HasPrefix(name, "user-space-") {
			var space core.Namespace
			if e := c.Live.Get(ctx, client.ObjectKey{Name: name}, &space); apierrors.IsNotFound(e) {
				c.status.mu.Lock()
				delete(c.status.success, name)
				c.status.mu.Unlock()
				return result, nil
			}
		}
		c.status.invalidate(name)
		if apierrors.IsNotFound(err) {
			return result, nil
		}
		return result, err
	}
	tracked = true
	if cm.Annotations[Installation] != string(c.Installation) {
		return result, errors.New("foreign network inventory")
	}
	inv, err := parse(&cm)
	if err != nil {
		return result, err
	}
	if err = c.identity(ctx); err != nil {
		return result, err
	}
	target, err := c.bind(ctx, name, inv.UID, inv.Owner)
	if err != nil {
		return result, err
	}
	in := network.Inputs{Target: target, State: inv.State, Internal: inv.Internal, WebhookHosts: inv.WebhookHosts, ProbeHosts: inv.ProbeHosts, Wizard: inv.Wizard}
	if inv.Wizard != nil || len(inv.WebhookHosts)+len(inv.ProbeHosts) > 0 {
		in.Nodes = &core.NodeList{}
		// The cache cannot report API pagination metadata for a complete inventory.
		if err = c.Live.List(ctx, in.Nodes); err != nil {
			return result, err
		}
	}
	var list net.NetworkPolicyList
	if err = c.Live.List(ctx, &list, client.InNamespace(name)); err != nil {
		return result, err
	}
	current := map[string]*net.NetworkPolicy{}
	if list.Continue != "" {
		return result, errors.New("partial network policy inventory")
	}
	for i := range list.Items {
		p := &list.Items[i]
		owned := p.Labels[network.ManagedBy] == network.Executor && p.Labels[network.ScopeLabel] == string(inv.UID) && p.Annotations[Installation] == string(c.Installation)
		pinned := p.UID != "" && p.ResourceVersion != "" && inv.Previous[p.Name] == string(p.UID)+"/"+p.ResourceVersion
		if (!owned && !pinned) || p.DeletionTimestamp != nil || len(p.OwnerReferences)+len(p.Finalizers) > 0 || len(p.Spec.Egress) > 0 || !slices.Equal(p.Spec.PolicyTypes, []net.PolicyType{net.PolicyTypeIngress}) {
			return result, fmt.Errorf("unowned policy %s/%s", name, p.Name)
		}
		if inv.State == network.InitialIsolation && (p.Name != "others-np" || len(p.Spec.Ingress) != 0) {
			return result, errors.New("cannot bootstrap over existing grants")
		}
		current[p.Name] = p
	}
	// Authenticated withdrawals take priority over unrelated broken sources.
	for _, uid := range inv.Withdrawn {
		if uid == "" {
			return result, errors.New("missing withdrawal generation")
		}
		for name, p := range current {
			next := network.WithdrawSource(p, uid)
			if next == nil {
				continue
			}
			if err = c.check(ctx, &cm, target); err != nil {
				return result, err
			}
			if err = c.Update(ctx, next); err != nil {
				return result, err
			}
			current[name] = next
		}
	}
	if name == "os-protected" && inv.State == network.Complete && c.enroll != nil {
		if err = c.runtimeSources(ctx, &inv); err != nil {
			return result, err
		}
	}
	for _, src := range inv.Dependencies {
		if slices.Contains(inv.Withdrawn, src.UID) {
			return result, errors.New("withdrawn source in inventory")
		}
		source, e := c.bind(ctx, src.Namespace, src.UID, src.Owner)
		if e != nil {
			return result, e
		}
		for _, svc := range src.Services {
			in.Dependencies = append(in.Dependencies, network.Dependency{Source: source, Service: svc})
		}
	}
	desired, err := network.Compile(in)
	if err != nil {
		return result, err
	}
	var activationErr error
	if inv.Wizard != nil {
		ready := false
		if c.activation != nil {
			ready, activationErr = c.activation(ctx, in, current["wizard-entry"] != nil)
		}
		if !ready {
			desired = slices.DeleteFunc(desired, func(p net.NetworkPolicy) bool { return p.Name == "wizard-entry" })
		}
	}
	if err = c.apply(ctx, &cm, target, current, desired); err != nil {
		return result, err
	}
	if activationErr != nil {
		return result, activationErr
	}
	if target.Owner != "" && c.enroll != nil && target.Namespace.Labels["gateway.olares.io/entry-enabled"] == "true" {
		if err := c.enroll(ctx, target); err != nil {
			return result, err
		}
	}
	if inv.Wizard != nil || target.Owner != "" && target.Namespace.Labels["gateway.olares.io/entry-enabled"] == "true" {
		return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
	}
	return reconcile.Result{RequeueAfter: time.Minute}, nil
}

func (c *Controller) check(ctx context.Context, cm *core.ConfigMap, target network.Binding) error {
	var live core.ConfigMap
	if err := c.Live.Get(ctx, client.ObjectKeyFromObject(cm), &live); err != nil {
		return err
	}
	if live.UID != cm.UID || live.ResourceVersion != cm.ResourceVersion || live.DeletionTimestamp != nil {
		return errors.New("network inventory changed")
	}
	b, err := c.bind(ctx, target.Namespace.Name, target.UID, target.Owner)
	if err != nil {
		return err
	}
	if b.Namespace.ResourceVersion != target.Namespace.ResourceVersion {
		return errors.New("target changed")
	}
	return ctx.Err()
}

func (c *Controller) apply(ctx context.Context, cm *core.ConfigMap, target network.Binding, current map[string]*net.NetworkPolicy, desired []net.NetworkPolicy) error {
	// Recheck the inventory and namespace before mutations. All updates and
	// deletes use native optimistic concurrency, so conflicts trigger a fresh read.
	for i := range desired {
		want := &desired[i]
		want.Annotations = map[string]string{Installation: string(c.Installation),
			"access.olares.io/network-revision": string(cm.UID) + "/" + cm.ResourceVersion,
			"access.olares.io/network-count":    strconv.Itoa(len(desired))}
		old := current[want.Name]
		delete(current, want.Name)
		if old != nil && old.Labels[network.ManagedBy] == network.Executor && maps.Equal(old.Annotations, want.Annotations) && old.Labels[network.ScopeLabel] == string(target.UID) && reflect.DeepEqual(old.Spec, want.Spec) {
			continue
		}
		if err := c.check(ctx, cm, target); err != nil {
			return err
		}
		if old == nil {
			if err := c.Create(ctx, want); err != nil {
				return err
			}
		} else {
			old.Spec = want.Spec
			old.Labels = want.Labels
			old.Annotations = want.Annotations
			if err := c.Update(ctx, old); err != nil {
				return err
			}
		}
	}
	for _, old := range current {
		if err := c.check(ctx, cm, target); err != nil {
			return err
		}
		if old.UID == "" || old.ResourceVersion == "" {
			return errors.New("policy missing deletion preconditions")
		}
		if err := c.Delete(ctx, old, client.Preconditions{UID: &old.UID, ResourceVersion: &old.ResourceVersion}); err != nil {
			return err
		}
	}
	return nil
}
