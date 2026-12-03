package access

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"strings"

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
func (b boundPolicy) applyTransport(ctx context.Context, c client.Client) error {
	var objects []DesiredObject
	for _, leg := range b.transportLegs() {
		if len(leg.from.selector) == 0 || len(leg.to.selector) == 0 ||
			leg.backendPort < 1 || leg.backendPort > 65535 || leg.servicePort < 1 || leg.servicePort > 65535 {
			return fmt.Errorf("invalid mesh transport binding")
		}
		out := b.transportPolicy(leg.from.namespace, leg.name+"-egress")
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
		out.Spec = netv1.NetworkPolicySpec{
			PodSelector: accessTransportSelector(leg.from.selector),
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
			Egress:      []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{leg.to.policyPeer()}, Ports: ports}},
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
		addresses := service.Spec.ClusterIPs
		if len(addresses) == 0 {
			addresses = []string{service.Spec.ClusterIP}
		}
		for _, address := range addresses {
			if ip, err := netip.ParseAddr(address); err == nil && ip.IsGlobalUnicast() {
				ip = ip.Unmap()
				out.Spec.Egress = append(out.Spec.Egress, netv1.NetworkPolicyEgressRule{
					To:    []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: netip.PrefixFrom(ip, ip.BitLen()).String()}}},
					Ports: []netv1.NetworkPolicyPort{{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(leg.servicePort))}},
				})
			}
		}
		for _, policy := range []*netv1.NetworkPolicy{&in, &out} {
			remove := false
			if policy == &in {
				var err error
				remove, err = mesh.HTTPMeshTransportConverged(ctx, c, policy.Namespace)
				if err != nil {
					return err
				}
			}
			obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(policy)
			if err != nil {
				return err
			}
			u := &unstructured.Unstructured{Object: obj}
			objects = append(objects, DesiredObject{GVK: u.GroupVersionKind(), Name: policy.Name, Namespace: policy.Namespace, Object: u, Delete: remove})
		}
	}
	return applyProjections(ctx, c, objects)
}

func (b boundPolicy) transportPolicy(namespace, suffix string) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		TypeMeta: metav1.TypeMeta{APIVersion: netv1.SchemeGroupVersion.String(), Kind: "NetworkPolicy"},
		ObjectMeta: metav1.ObjectMeta{
			Name: b.policy.ProjectionID + "-transport-" + suffix, Namespace: namespace,
			Labels: map[string]string{
				ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: projectionOwner(b.policy),
				security.RouteControlComponentLabel: security.AccessTransportComponentValue,
			},
		},
	}
}

// SyncAccessTransports projects only approved bindings whose independent L7
// writer has already published the exact identities, routes and permissions.
func SyncAccessTransports(ctx context.Context, c client.Client) error {
	var policies unstructured.UnstructuredList
	policies.SetGroupVersionKind(accessGVK("AppAccessPolicyList"))
	if err := c.List(ctx, &policies, client.InNamespace(PolicyNamespace)); err != nil && !meta.IsNoMatchError(err) && !apierrors.IsNotFound(err) {
		return err
	}
	valid := map[string]bool{}
	var result error
	for i := range policies.Items {
		u := &policies.Items[i]
		b, err := readBinding(u)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		valid[projectionOwner(b.policy)] = true
		err = b.syncTransport(ctx, c, u)
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", u.GetName(), err))
		}
	}
	return errors.Join(result, pruneAccessTransports(ctx, c, "", valid))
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

func (b boundPolicy) transportWithdrawn(ctx context.Context, c client.Reader) error {
	var policies netv1.NetworkPolicyList
	if err := c.List(ctx, &policies, client.MatchingLabels{ManagedByLabel: ManagedByAccessPolicy, PolicyNameLabel: projectionOwner(b.policy), security.RouteControlComponentLabel: security.AccessTransportComponentValue}); err != nil {
		return err
	}
	if len(policies.Items) > 0 {
		return fmt.Errorf("waiting for network controller to withdraw transport for %s", b.policy.Name)
	}
	return nil
}

func (b boundPolicy) syncTransport(ctx context.Context, c client.Client, u *unstructured.Unstructured) error {
	if !u.GetDeletionTimestamp().IsZero() || b.policy.DesiredState != DesiredActive {
		return pruneAccessTransports(ctx, c, projectionOwner(b.policy), nil)
	}
	err := b.resolve(ctx, c)
	if err == nil {
		err = b.approvedTransportReady(ctx, c)
	}
	if err == nil {
		err = b.stillActive(ctx, c)
	}
	if err == nil {
		err = b.applyTransport(ctx, c)
	}
	if err != nil {
		return errors.Join(err, pruneAccessTransports(ctx, c, projectionOwner(b.policy), nil))
	}
	return nil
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
		desired = append(out, in[1:]...)
		desired = append(desired, route, b.referenceGrant())
	} else {
		if err := b.checkTarget(ctx, c); err != nil {
			return err
		}
		plan, err := CompilePolicy(b.policy, true)
		if err != nil {
			return err
		}
		desired, err = BuildLinkerdObjects(plan, b.policy)
		if err != nil {
			return err
		}
		ok, err := routeReady(ctx, c, desired[2], "policy.linkerd.io", "Server", b.policy.Namespace, desired[0].Name, "")
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("target route is not accepted")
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
