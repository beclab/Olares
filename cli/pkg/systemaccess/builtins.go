package systemaccess

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Check the destination of each login and desktop service, including its
// real endpoint controller. A healthy receiver cannot prove these are usable.
type builtin struct {
	namespace, deployment, account, service string
	port, target                            int32
}

func builtinServices(user string) []builtin {
	space := "user-space-" + user
	return []builtin{
		{space, "authelia-deployment", "bfl-login", "authelia-svc", 80, 80},
		{space, "olares-app-deployment", "system-frontend", "dashboard-service", 80, 81},
		{"os-framework", "authelia-backend", "authelia-backend", "authelia-backend", 9091, 9091},
		{"os-framework", "market-deployment", "market-sa", "appstore-service", 81, 8080},
	}
}

func checkBuiltins(ctx context.Context, c client.Reader, user string) (string, error) {
	var bfl apps.StatefulSet
	key := client.ObjectKey{Namespace: "user-space-" + user, Name: "bfl"}
	if err := c.Get(ctx, key, &bfl); err != nil {
		return key.String(), err
	}
	if bfl.UID == "" || bfl.DeletionTimestamp != nil || systemcomponents.AssertStatefulSetReady(&bfl) != nil {
		return key.String(), nil
	}
	return checkReceivers(ctx, c, builtinServices(user))
}

// MiddlewareReady uses the same live Service, ReplicaSet, Pod and proxy
// checks as user installation. Do not accept a stale endpoint from bootstrap.
func MiddlewareReady(ctx context.Context, c client.Reader) (bool, error) {
	pending, err := checkReceivers(ctx, c, []builtin{{"os-platform", "tapr-middleware", "middleware-operator", "middleware-service", 80, 9080}})
	return pending == "" && err == nil, err
}

func checkReceivers(ctx context.Context, c client.Reader, receivers []builtin) (string, error) {
	for _, b := range receivers {
		key := client.ObjectKey{Namespace: b.namespace, Name: b.deployment}
		var deployment apps.Deployment
		if err := c.Get(ctx, key, &deployment); err != nil {
			return key.String(), err
		}
		if deployment.UID == "" || deployment.DeletionTimestamp != nil || deployment.Status.Replicas > deployment.Status.UpdatedReplicas || systemcomponents.AssertDeploymentReady(&deployment) != nil {
			return key.String(), nil
		}
		template := deployment.Spec.Template
		if template.Spec.ServiceAccountName != b.account || template.Annotations["linkerd.io/inject"] != "enabled" || deployment.Spec.Selector == nil || len(deployment.Spec.Selector.MatchLabels) == 0 {
			return key.String(), fmt.Errorf("unexpected receiver identity")
		}
		key.Name = b.service
		var service core.Service
		if err := c.Get(ctx, key, &service); err != nil {
			return key.String(), err
		}
		if service.UID == "" || service.DeletionTimestamp != nil || service.Spec.Type != core.ServiceTypeClusterIP || service.Spec.PublishNotReadyAddresses || !maps.Equal(service.Spec.Selector, deployment.Spec.Selector.MatchLabels) || !slices.ContainsFunc(service.Spec.Ports, func(p core.ServicePort) bool {
			return p.Protocol == core.ProtocolTCP && p.Port == b.port && p.TargetPort == intstr.FromInt32(b.target)
		}) {
			return key.String(), fmt.Errorf("invalid receiver service")
		}
		var endpoints discovery.EndpointSliceList
		if err := c.List(ctx, &endpoints, client.InNamespace(b.namespace), client.MatchingLabels{discovery.LabelServiceName: b.service}); err != nil {
			return key.String(), err
		}
		if endpoints.Continue != "" {
			return key.String(), fmt.Errorf("incomplete endpoint inventory")
		}
		ok, err := receiverReady(ctx, c, &deployment, &service, b.target, endpoints.Items, map[types.UID]*core.Pod{})
		if err != nil || !ok {
			return key.String(), err
		}
	}
	return "", nil
}

func receiverReady(ctx context.Context, c client.Reader, server *apps.Deployment, svc *core.Service, port int32, endpoints []discovery.EndpointSlice, pods map[types.UID]*core.Pod) (bool, error) {
	ready := false
	for i := range endpoints {
		s := &endpoints[i]
		if s.Labels[discovery.LabelServiceName] != svc.Name || s.DeletionTimestamp != nil {
			continue
		}
		if !metav1.IsControlledBy(s, svc) {
			return false, fmt.Errorf("unowned receiver endpoints")
		}
		if !slices.ContainsFunc(s.Ports, func(p discovery.EndpointPort) bool {
			return p.Protocol != nil && *p.Protocol == core.ProtocolTCP && p.Port != nil && *p.Port == port
		}) {
			continue
		}
		for _, e := range s.Endpoints {
			if e.Conditions.Ready == nil || !*e.Conditions.Ready || e.Conditions.Terminating != nil && *e.Conditions.Terminating {
				continue
			}
			ref := e.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != svc.Namespace || ref.UID == "" || ref.Name == "" {
				return false, fmt.Errorf("invalid receiver pod reference")
			}
			pod := pods[ref.UID]
			if pod == nil {
				pod = &core.Pod{}
				if err := c.Get(ctx, client.ObjectKey{Namespace: svc.Namespace, Name: ref.Name}, pod); err != nil {
					return false, err
				}
				owner := metav1.GetControllerOf(pod)
				if owner == nil || owner.Kind != "ReplicaSet" || owner.UID == "" || pod.Spec.ServiceAccountName != server.Spec.Template.Spec.ServiceAccountName || pod.Labels["linkerd.io/control-plane-ns"] != "os-mesh" || !slices.ContainsFunc(pod.Status.ContainerStatuses, func(s core.ContainerStatus) bool { return s.Name == "linkerd-proxy" && s.Ready }) && !slices.ContainsFunc(pod.Status.InitContainerStatuses, func(s core.ContainerStatus) bool { return s.Name == "linkerd-proxy" && s.Ready }) {
					return false, fmt.Errorf("unexpected receiver workload")
				}
				var rs apps.ReplicaSet
				if err := c.Get(ctx, client.ObjectKey{Namespace: svc.Namespace, Name: owner.Name}, &rs); err != nil {
					return false, err
				}
				if rs.UID != owner.UID || !metav1.IsControlledBy(&rs, server) {
					return false, fmt.Errorf("unexpected receiver deployment")
				}
				if rs.DeletionTimestamp != nil || pod.DeletionTimestamp != nil || pod.Status.Phase != core.PodRunning || !slices.ContainsFunc(pod.Status.Conditions, func(cond core.PodCondition) bool {
					return cond.Type == core.PodReady && cond.Status == core.ConditionTrue
				}) {
					return false, nil
				}
				pods[ref.UID] = pod
			}
			if ref.UID != pod.UID || ref.Name != pod.Name || len(e.Addresses) == 0 {
				return false, fmt.Errorf("stale receiver pod reference")
			}
			for _, addr := range e.Addresses {
				if !slices.ContainsFunc(pod.Status.PodIPs, func(ip core.PodIP) bool { return ip.IP == addr }) {
					return false, fmt.Errorf("receiver address does not match pod")
				}
			}
			ready = true
		}
	}
	return ready, nil
}
