// Package controller publishes network baselines only for explicitly enrolled namespaces.
package controller

import (
	"context"
	"crypto/sha256"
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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	Workload                 types.UID         `json:"Workload,omitempty"`
	Previous                 map[string]string `json:"Previous,omitempty"` // Legacy inventory, never a source of grants.
	Withdrawn                []types.UID
	UID                      types.UID
	Owner                    string
	State                    network.State
	LegacyBaseline           bool `json:"Baseline,omitempty"` // Read old runtime receipts only.
	Dependencies             []Source
	Internal                 []network.AppPort
	WebhookHosts, ProbeHosts []netip.Addr
	Wizard                   *network.Bootstrap
}

type Source struct {
	Namespace, Owner string
	UID              types.UID
	Services         []string `json:",omitempty"`
}

type Controller struct {
	release     releaseScope
	cutover     *accessCheck
	nodes       client.Reader
	reader      client.Reader
	enroll      func(context.Context, network.Binding) error
	sweep       func(context.Context, *core.ConfigMap, network.Binding) error
	wizardOwner func(context.Context, network.Binding) (types.UID, error)
	activation  func(context.Context, network.Inputs, types.UID, bool) (bool, error)
	stage       func(context.Context, *core.ConfigMap) error
	client.Client
	Live                  client.Reader
	Installation, Account types.UID
	status                readiness
}

func sweepRevision(cm *core.ConfigMap, t network.Binding) string {
	if cm == nil {
		return string(t.UID)
	}
	return string(t.UID) + "/" + string(cm.UID) + "/" + cm.ResourceVersion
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
	if key.Namespace == Control && c.cutover != nil && strings.HasPrefix(key.Name, "entry-user-space-") {
		return c.checkAccess(ctx, key)
	}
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
		if tracked && (c.release.namespaces == nil || c.release.namespaces[name] != "") {
			c.status.record(name, err == nil || errors.Is(err, errRetired))
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var cm *core.ConfigMap
	var inv Inventory
	switch {
	case c.release.namespaces[name] != "":
		tracked = true
		inv = c.baseline(name)
	case name == "os-gpu" && c.release.namespaces != nil:
		inv, err = c.gpu(ctx)
		if err != nil || inv.UID == "" {
			return result, err
		}
		tracked = true
	default:
		cm = &core.ConfigMap{}
		if err = c.Live.Get(ctx, key, cm); err != nil {
			if apierrors.IsNotFound(err) {
				c.status.mu.Lock()
				_, trackedBefore := c.status.success[name]
				c.status.mu.Unlock()
				if !trackedBefore {
					c.status.swept.Delete(name)
					c.status.verified.Delete(name)
					return result, nil
				}
				var space core.Namespace
				if e := c.Live.Get(ctx, client.ObjectKey{Name: name}, &space); apierrors.IsNotFound(e) || e == nil && space.DeletionTimestamp != nil {
					c.status.swept.Delete(name)
					c.status.verified.Delete(name)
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
		inv, err = parse(cm)
		if err != nil {
			return result, err
		}
		// A previous installer's static records cannot enroll new targets.
		if c.release.namespaces != nil && inv.Workload == "" && cm.Labels[RuntimeTenant] != string(c.Installation) {
			return result, nil
		}
	}
	if err = c.identity(ctx); err != nil {
		return result, err
	}
	target, err := c.bind(ctx, name, inv.UID, inv.Owner)
	if err != nil {
		return result, err
	}
	if cm == nil && (slices.Contains(platforms, name) && (name != "os-protected") != network.SystemPeer(target.Namespace) || target.Namespace.Labels["bytetrade.io/ns-owner"] != inv.Owner || inv.Owner != "" && (target.Namespace.Labels[entryEnabled] != "true" || target.Namespace.Annotations[RuntimeTenant] != "")) {
		return result, errors.New("unverified release namespace")
	}
	in := network.Inputs{Target: target, State: inv.State, Internal: inv.Internal, WebhookHosts: inv.WebhookHosts, ProbeHosts: inv.ProbeHosts, Wizard: inv.Wizard}
	var withdrawn error
	if inv.Workload != "" {
		if e := c.workload(ctx, cm, &in, inv.Workload); e != nil {
			if !gone(e) {
				return result, e
			}
			// A lost identity may only retain default isolation. A transient
			// read error above must never be interpreted as a revocation.
			c.status.verified.Delete(name)
			withdrawn = fmt.Errorf("%w: %s", errRetired, name)
			in = network.Inputs{Target: target, State: network.Revoked}
		}
	}
	if withdrawn == nil && (inv.Workload != "" || target.Owner != "" || network.SystemPeer(target.Namespace) || inv.Wizard != nil || len(inv.WebhookHosts)+len(inv.ProbeHosts) > 0) {
		in.Nodes = &core.NodeList{}
		if c.nodes != nil && inv.Wizard == nil && len(inv.WebhookHosts)+len(inv.ProbeHosts) == 0 {
			// The manager cache is a complete local index; it has no API pages.
			var cached core.NodeList
			if err = c.nodes.List(ctx, &cached); err != nil {
				return result, err
			}
			in.Nodes.Items = cached.Items
		} else if err = c.Live.List(ctx, in.Nodes); err != nil {
			return result, err
		}
	}
	var list net.NetworkPolicyList
	if err = c.Live.List(ctx, &list, client.InNamespace(name)); err != nil {
		return result, err
	}
	current := map[string]*net.NetworkPolicy{}
	if list.Continue != "" || list.RemainingItemCount != nil && *list.RemainingItemCount != 0 {
		return result, errors.New("partial network policy inventory")
	}
	for i := range list.Items {
		p := &list.Items[i]
		if p.UID == "" || p.ResourceVersion == "" || p.DeletionTimestamp != nil {
			return result, fmt.Errorf("incomplete or terminating policy %s/%s", name, p.Name)
		}
		if inv.State == network.InitialIsolation && (!c.owns(p, inv.UID) || p.Name != "others-np" || len(p.Spec.Ingress) != 0) {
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
			if !c.owns(p, inv.UID) {
				continue
			}
			next := network.WithdrawSource(p, uid)
			if next == nil {
				continue
			}
			if err = c.check(ctx, cm, target); err != nil {
				return result, err
			}
			if err = c.Update(ctx, next); err != nil {
				return result, err
			}
			current[name] = next
		}
	}
	if inv.LegacyBaseline || cm != nil && cm.Labels[RuntimeTenant] != "" {
		if inv.Workload != "" || inv.State != network.Complete || len(inv.Dependencies) == 0 {
			return result, errors.New("invalid baseline inventory")
		}
		for i := range inv.Dependencies {
			src := &inv.Dependencies[i]
			services := network.BaselineServices(name, src.Namespace)
			if src.UID == "" || src.Namespace == "" || len(src.Services) != 0 && (inv.LegacyBaseline || !slices.Equal(src.Services, services)) {
				return result, errors.New("expected a namespace identity only")
			}
			src.Services = services
		}
	}
	if (name == "os-protected" || network.SystemPeer(target.Namespace)) && inv.State == network.Complete && c.enroll != nil {
		if err = c.runtimeSources(ctx, &inv, name); err != nil {
			return result, err
		}
	}
	for _, src := range inv.Dependencies {
		if len(src.Services) == 0 {
			continue
		}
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
	// Check completion before consulting the original node address. A completed
	// owner may upgrade with a new address and no Wizard in the new inventory.
	var activationErr error
	var owner types.UID
	if c.wizardOwner != nil && inv.Workload == "" && target.Owner != "" && name == "user-space-"+target.Owner {
		prior, _ := c.status.swept.Load(name)
		if in.Wizard != nil || prior != sweepRevision(cm, target) && target.Namespace.Annotations["meta.helm.sh/release-name"] == "settings" {
			owner, activationErr = c.wizardOwner(ctx, target)
			if owner == "" || activationErr != nil {
				in.Wizard = nil
			}
		}
	}
	desired, err := network.Compile(in)
	if err != nil {
		return result, err
	}
	if activationErr == nil && c.sweep != nil && name != "os-framework" && name != "os-protected" {
		if err = c.sweep(ctx, cm, target); err != nil {
			return result, err
		}
	}
	if in.Wizard != nil {
		ready := false
		if c.activation != nil {
			ready, activationErr = c.activation(ctx, in, owner, current["wizard-entry"] != nil)
		}
		if !ready {
			desired = slices.DeleteFunc(desired, func(p net.NetworkPolicy) bool { return p.Name == "wizard-entry" })
		}
	}
	desired = preserveEgress(target.Namespace, current, desired)
	// A retired workload still requires isolation. Its remaining deny policy
	// must not acknowledge a successful installation or credential cutover.
	var revision string
	if in.State == network.Complete && activationErr == nil {
		if cm == nil {
			revision = string(target.UID)
		} else {
			revision = networkRevision(cm)
		}
	}
	if err = c.apply(ctx, cm, target, current, desired, revision); err != nil {
		return result, err
	}
	if withdrawn != nil {
		return result, withdrawn
	}
	if inv.Workload != "" {
		c.status.verified.Store(name, workloadPin{inv.UID, inv.Workload})
	}
	if activationErr != nil {
		return result, activationErr
	}
	if inv.Workload == "" && target.Owner != "" && c.enroll != nil && target.Namespace.Labels["gateway.olares.io/entry-enabled"] == "true" {
		if err := c.enroll(ctx, target); err != nil {
			return result, err
		}
	}
	if inv.Workload != "" {
		return reconcile.Result{RequeueAfter: 30 * time.Second}, nil
	}
	if inv.Wizard != nil || target.Owner != "" && target.Namespace.Labels["gateway.olares.io/entry-enabled"] == "true" {
		return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
	}
	return reconcile.Result{RequeueAfter: time.Minute}, nil
}

func (c *Controller) check(ctx context.Context, cm *core.ConfigMap, target network.Binding) error {
	if cm != nil {
		var live core.ConfigMap
		if err := c.Live.Get(ctx, client.ObjectKeyFromObject(cm), &live); err != nil {
			return err
		}
		if live.UID != cm.UID || live.ResourceVersion != cm.ResourceVersion || live.DeletionTimestamp != nil {
			return errors.New("network inventory changed")
		}
	}
	b, err := c.bind(ctx, target.Namespace.Name, target.UID, target.Owner)
	if err != nil {
		return err
	}
	if b.Namespace.ResourceVersion != target.Namespace.ResourceVersion {
		return errors.New("target changed")
	}
	return c.identity(ctx)
}

func hasIsolation(policies map[string]*net.NetworkPolicy) bool {
	for _, p := range policies {
		s := p.Spec
		if slices.Contains(s.PolicyTypes, net.PolicyTypeIngress) && len(s.Ingress) == 0 && len(s.PodSelector.MatchLabels)+len(s.PodSelector.MatchExpressions) == 0 {
			return true
		}
	}
	return false
}

func (c *Controller) owns(p *net.NetworkPolicy, uid types.UID) bool {
	return p.Labels[network.ManagedBy] == network.Executor && p.Labels[network.ScopeLabel] == string(uid) &&
		p.Annotations[Installation] == string(c.Installation) && len(p.OwnerReferences) == 0 && len(p.Finalizers) == 0
}

func (c *Controller) remove(ctx context.Context, cm *core.ConfigMap, target network.Binding, p *net.NetworkPolicy) error {
	if err := c.check(ctx, cm, target); err != nil {
		return err
	}
	if p.UID == "" || p.ResourceVersion == "" {
		return errors.New("policy missing deletion preconditions")
	}
	if err := c.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}); err != nil {
		return err
	}
	if len(p.Finalizers) > 0 {
		return fmt.Errorf("waiting for network policy %s/%s finalizers", p.Namespace, p.Name)
	}
	return nil
}

// Ingress takeover must not silently drop existing egress isolation. Rebuild
// the independent egress half first, without inheriting labels or ingress grants.
// Identical specs share a name so retries never accumulate duplicates.
func preserveEgress(ns *core.Namespace, current map[string]*net.NetworkPolicy, desired []net.NetworkPolicy) []net.NetworkPolicy {
	isolated := map[string]net.NetworkPolicy{}
	for _, old := range current {
		if !slices.Contains(old.Spec.PolicyTypes, net.PolicyTypeEgress) {
			continue
		}
		spec := net.NetworkPolicySpec{PodSelector: old.Spec.PodSelector, PolicyTypes: []net.PolicyType{net.PolicyTypeEgress}, Egress: old.Spec.Egress}
		raw, _ := json.Marshal(spec)
		name := fmt.Sprintf("egress-%x", sha256.Sum256(raw))[:39]
		isolated[name] = net.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns.Name, Labels: map[string]string{network.ManagedBy: network.Executor, network.ScopeLabel: string(ns.UID)}}, Spec: spec}
	}
	if len(isolated) == 0 {
		return desired
	}
	rules := make([]net.NetworkPolicy, 0, len(isolated)+len(desired))
	for _, k := range slices.Sorted(maps.Keys(isolated)) {
		rules = append(rules, isolated[k])
	}
	return append(rules, desired...)
}

func networkRevision(cm *core.ConfigMap) string {
	return string(cm.UID) + "/" + cm.ResourceVersion
}

func (c *Controller) apply(ctx context.Context, cm *core.ConfigMap, target network.Binding, current map[string]*net.NetworkPolicy, desired []net.NetworkPolicy, revision string) error {
	// Recheck the inventory and namespace before mutations. All updates and
	// deletes use native optimistic concurrency, so conflicts trigger a fresh read.
	for i := range desired {
		want := &desired[i]
		want.Annotations = map[string]string{Installation: string(c.Installation),
			"access.olares.io/network-revision": revision,
			"access.olares.io/network-count":    strconv.Itoa(len(desired))}
		old := current[want.Name]
		delete(current, want.Name)
		if old != nil && !c.owns(old, target.UID) {
			// A colliding legacy default deny may be the last isolation policy.
			// Keep an independent deny until the new baseline is in place.
			if want.Name == "others-np" && !hasIsolation(current) {
				if err := c.check(ctx, cm, target); err != nil {
					return err
				}
				guard := want.DeepCopy()
				guard.Name, guard.GenerateName = "", "olares-isolation-"
				if err := c.Create(ctx, guard); err != nil {
					return err
				}
				// Keep the guard across failures and retire it with the old policies
				// once every replacement has been written.
				current[guard.Name] = guard
			}
			if err := c.remove(ctx, cm, target, old); err != nil {
				return err
			}
			old = nil
		}
		if old != nil && maps.Equal(old.Annotations, want.Annotations) && maps.Equal(old.Labels, want.Labels) && reflect.DeepEqual(old.Spec, want.Spec) {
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
		if err := c.remove(ctx, cm, target, old); err != nil {
			return err
		}
	}
	return nil
}
