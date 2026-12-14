package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type accessTransportPeer struct {
	namespace string
	selector  map[string]string
}

func accessTransportSelector(selector map[string]string) metav1.LabelSelector {
	match := maps.Clone(selector)
	match["linkerd.io/control-plane-ns"] = mesh.LinkerdNamespace
	return metav1.LabelSelector{MatchLabels: match}
}

func (peer accessTransportPeer) policyPeer() netv1.NetworkPolicyPeer {
	return netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": peer.namespace}},
		PodSelector:       ptr.To(accessTransportSelector(peer.selector)),
	}
}

type accessTransportLeg struct {
	name        string
	from, to    accessTransportPeer
	service     string
	servicePort int32
	backendPort int32
}

func (b boundPolicy) transportLegs() []accessTransportLeg {
	source := accessTransportPeer{b.policy.SourceSANamespace, b.sourceSelector}
	target := accessTransportPeer{b.policy.Namespace, b.policy.TargetSelector}
	port, _, _ := unstructured.NestedInt64(b.target, "service", "servicePort")
	backend := accessTransportLeg{
		name: "target", from: source, to: target, service: bindingRef(b.target, "service").Name,
		servicePort: int32(port), backendPort: b.policy.ServerPort,
	}
	if b.policy.RouteMode == RouteModeDirect {
		return []accessTransportLeg{backend}
	}
	gateway := accessTransportPeer{internalNamespace, internalSelector()}
	backend.from = gateway
	return []accessTransportLeg{
		{name: "gateway", from: source, to: gateway, service: internalGateway, servicePort: internalPort, backendPort: internalPort},
		backend,
	}
}

// The standalone controller owns both transport legs and revalidates each destination.
func (b boundPolicy) collectTransport(ctx context.Context, c client.Client, objects *[]DesiredObject) error {
	for _, leg := range b.transportLegs() {
		if len(leg.from.selector) == 0 || len(leg.to.selector) == 0 ||
			leg.backendPort < 1 || leg.backendPort > 65535 || leg.servicePort < 1 || leg.servicePort > 65535 {
			return fmt.Errorf("invalid mesh transport binding")
		}
		in := b.transportPolicy(leg.to.namespace, leg.name+"-ingress")
		ports := []netv1.NetworkPolicyPort{
			{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(leg.backendPort))},
			{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(4143))},
		}
		in.Spec = netv1.NetworkPolicySpec{
			PodSelector: accessTransportSelector(leg.to.selector),
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
			Ingress:     []netv1.NetworkPolicyIngressRule{{From: []netv1.NetworkPolicyPeer{leg.from.policyPeer()}, Ports: ports}},
		}
		var service corev1.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: leg.to.namespace, Name: leg.service}, &service); err != nil {
			return err
		}
		expected := maps.Clone(leg.to.selector)
		if leg.name == "gateway" && service.Spec.Selector["app.kubernetes.io/name"] == "envoy" {
			expected["app.kubernetes.io/name"] = "envoy"
		}
		if !maps.Equal(service.Spec.Selector, expected) || !service.DeletionTimestamp.IsZero() ||
			service.Spec.Type == corev1.ServiceTypeExternalName ||
			(leg.name == "target" && string(service.UID) != bindingRef(b.target, "service").UID) {
			return fmt.Errorf("mesh transport Service %s/%s changed since binding", service.Namespace, service.Name)
		}
		if leg.name == "target" {
			workload, err := boundWorkload(ctx, c, b.target)
			if err != nil {
				return err
			}
			obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&service)
			if err != nil {
				return err
			}
			if _, err := boundPort(b.target, obj, workload.Object, b.targetPortName); err != nil {
				return err
			}
		}

		obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&in)
		if err != nil {
			return err
		}
		u := &unstructured.Unstructured{Object: obj}
		*objects = append(*objects, DesiredObject{GVK: u.GroupVersionKind(), Name: in.Name, Namespace: in.Namespace, Object: u})
	}
	return nil
}

const contributors = "access.olares.io/contributors"

// Include both namespace incarnations, the actual workload selectors and
// enforced ports. Two identical legs can serve several independent grants.
func (b boundPolicy) legID(leg accessTransportLeg) string {
	nsUID := func(ns string) string {
		if ns == internalNamespace {
			return bindingRef(b.scope, "gatewayRef").UID
		}
		if ns == b.policy.Namespace {
			return bindingRef(b.target, "namespaceRef").UID
		}
		return bindingRef(b.source, "namespaceRef").UID
	}
	raw, _ := json.Marshal([]any{leg.from.namespace, nsUID(leg.from.namespace), leg.from.selector, leg.to.namespace, nsUID(leg.to.namespace), leg.to.selector, "TCP", leg.backendPort, 4143})
	return fmt.Sprintf("grant-l4-%x", sha256.Sum256(raw))[:35]
}

func (b boundPolicy) transportPolicy(namespace, suffix string) netv1.NetworkPolicy {
	id := projectionOwner(b.policy)
	for _, leg := range b.transportLegs() {
		if suffix == leg.name+"-ingress" && leg.to.namespace == namespace && len(leg.from.selector) > 0 && len(leg.to.selector) > 0 {
			id = b.legID(leg)
		}
	}
	return netv1.NetworkPolicy{
		TypeMeta: metav1.TypeMeta{APIVersion: netv1.SchemeGroupVersion.String(), Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{
			Name: id + "-transport-" + suffix, Namespace: namespace,
			Labels: map[string]string{
				ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: id,
				security.RouteControlComponentLabel: security.AccessTransportComponentValue,
				catalog.PolicyClassLabel:            "app-access",
			},
		},
	}
}

// SyncAccessTransports projects only approved bindings whose independent L7
// writer has already published the exact identities, routes and permissions.
func SyncAccessTransports(ctx context.Context, c client.Client) error {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	var policies unstructured.UnstructuredList
	policies.SetGroupVersionKind(accessGVK("AppAccessPolicyList"))
	if err := c.List(ctx, &policies, client.InNamespace(PolicyNamespace)); err != nil && !meta.IsNoMatchError(err) && !apierrors.IsNotFound(err) {
		return err
	}
	type shared struct {
		object DesiredObject
		owners []string
	}
	groups := map[string]*shared{}
	var result error
	for i := range policies.Items {
		u := &policies.Items[i]
		if objectMap(u.Object, "spec", "binding", "systemRuleRef") != nil || u.GetDeletionTimestamp() != nil || value(u.Object, "spec", "desiredState") != DesiredActive {
			continue
		}
		b, err := readBinding(u)
		if err == nil {
			err = b.resolve(ctx, c)
		}
		if err == nil {
			err = b.approvedTransportReady(ctx, c)
		}
		var objects []DesiredObject
		if err == nil {
			err = b.collectTransport(ctx, c, &objects)
		}
		if err == nil {
			err = b.stillActive(ctx, c)
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", u.GetName(), err))
			continue
		}
		for _, d := range objects {
			id := d.Object.GetLabels()[PolicyNameLabel]
			g := groups[id]
			if g == nil {
				g = &shared{object: d}
				groups[id] = g
			}
			if g.object.Namespace != d.Namespace || g.object.Name != d.Name || !reflect.DeepEqual(g.object.Object.Object["spec"], d.Object.Object["spec"]) {
				return fmt.Errorf("conflicting transport identity %s", id)
			}
			g.owners = append(g.owners, b.policy.ProjectionID)
		}
	}
	valid := map[string]bool{}
	var desired []DesiredObject
	for id, g := range groups {
		sort.Strings(g.owners)
		members := strings.Join(slices.Compact(g.owners), ",")
		if len(members) > 65536 {
			result = errors.Join(result, fmt.Errorf("transport contributor budget exceeded"))
			continue
		}
		g.object.Object.SetAnnotations(map[string]string{contributors: members})
		valid[id] = true
		desired = append(desired, g.object)
	}
	if err := pruneAccessTransports(ctx, c, "", valid); err != nil {
		return errors.Join(result, err)
	}
	for _, d := range desired {
		result = errors.Join(result, applyProjections(ctx, c, []DesiredObject{d}))
	}
	return result
}

// Withdrawal uses the persisted ownership labels even if a bound Service or
// namespace has disappeared. A failed delete must not retain the other legs.
func pruneAccessTransports(ctx context.Context, c client.Client, owner string, keep map[string]bool) error {
	labels := client.MatchingLabels{ManagedByLabel: ManagedByAccessPolicy, security.RouteControlComponentLabel: security.AccessTransportComponentValue}
	if owner != "" {
		labels[PolicyNameLabel] = owner
	}
	var live netv1.NetworkPolicyList
	if err := c.List(ctx, &live, labels); err != nil {
		return err
	}
	var result error
	for i := range live.Items {
		p := &live.Items[i]
		id := p.Labels[PolicyNameLabel]
		if keep[id] || !strings.HasPrefix(id, "grant-") || !strings.HasPrefix(p.Name, id+"-transport-") {
			continue
		}
		result = errors.Join(result, client.IgnoreNotFound(c.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion})))
	}
	return result
}

func (b boundPolicy) approvedTransportReady(ctx context.Context, c client.Client) error {
	var desired []DesiredObject
	if b.policy.RouteMode == RouteModeViaAppGateway {
		if err := b.checkGateway(ctx, c); err != nil {
			return err
		}
		in, out, err := b.gatewayProjections()
		if err != nil {
			return err
		}
		route := b.gatewayRoute()
		if err := b.gatewayRoutesReady(ctx, c, route, in, out); err != nil {
			return err
		}
		desired = append(out.all(), in.identity, in.route, in.authorization, route, b.referenceGrant())
	} else {
		if err := b.checkTarget(ctx, c); err != nil {
			return err
		}
		groups, err := directObjects(b.policy)
		if err != nil {
			return err
		}
		for _, objects := range groups {
			desired = append(desired, objects.all()...)
			ok, err := routeReady(ctx, c, objects.route, "policy.linkerd.io", "Server", b.policy.Namespace, objects.server.Name, "")
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("target route is not accepted")
			}
		}
	}
	for _, d := range desired {
		var live unstructured.Unstructured
		live.SetGroupVersionKind(d.GVK)
		if err := c.Get(ctx, client.ObjectKeyFromObject(d.Object), &live); err != nil {
			return err
		}
		if !live.GetDeletionTimestamp().IsZero() || live.GetLabels()[ManagedByLabel] != ManagedByAccessPolicy || live.GetLabels()[PolicyNameLabel] != d.Object.GetLabels()[PolicyNameLabel] || !reflect.DeepEqual(live.Object["spec"], d.Object.Object["spec"]) {
			return fmt.Errorf("access projection %s/%s is not current", d.Namespace, d.Name)
		}
	}
	return nil
}
