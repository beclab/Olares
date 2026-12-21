package webhook

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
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
		{"os-framework", "market-deployment", "market-sa", "market-desktop", 81, 8080},
		{"os-framework", "vault-server", "bfl-vault", "vault-server", 3000, 3000},
		{"os-framework", "files", "files-server", "files-desktop", 8189, 8189},
		{"os-protected", "integration-api", "integration", "integration-api", 8090, 8090},
		{"os-protected", "infisical-deployment", "infisical-sa", "infisical-service", 8080, 8080},
	}
}

func checkBuiltins(ctx context.Context, c client.Reader, user string, completed bool, extra ...access.RequiredReceiver) (string, error) {
	var bfl apps.StatefulSet
	key := client.ObjectKey{Namespace: "user-space-" + user, Name: "bfl"}
	if err := c.Get(ctx, key, &bfl); err != nil {
		return key.String(), err
	}
	if !access.LauncherOwned(bfl.ObjectMeta, user) || !rolloutReady(bfl.Generation, bfl.Status.ObservedGeneration, bfl.Spec.Replicas, bfl.Status.UpdatedReplicas, bfl.Status.ReadyReplicas) || bfl.Status.UpdateRevision != "" && bfl.Status.CurrentRevision != bfl.Status.UpdateRevision {
		return key.String(), nil
	}
	services := builtinServices(user)
	if len(extra) > 0 {
		// Keep every legacy dependency until its own replacement is present.
		for _, r := range extra {
			services = slices.DeleteFunc(services, func(old builtin) bool { return old.namespace == r.Namespace && old.service == r.Service })
			b := builtin{r.Namespace, r.Workload.Name, r.Account, r.Service, r.Port, 0}
			if pending, err := checkReceiver(ctx, c, b, &r); pending != "" || err != nil {
				return pending, err
			}
		}
	}
	if !completed {
		services = append(services, builtin{key.Namespace, "wizard", "bfl-wizard", "wizard", 80, 80})
	}
	return checkReceivers(ctx, c, services)
}

// MiddlewareReady uses the same live Service, ReplicaSet, Pod and proxy
// checks as user installation. Do not accept a stale endpoint from bootstrap.
func MiddlewareReady(ctx context.Context, c client.Reader) (bool, error) {
	pending, err := checkReceivers(ctx, c, []builtin{{"os-platform", "tapr-middleware", "middleware-operator", "middleware-service", 80, 9080}})
	return pending == "" && err == nil, err
}

func checkReceivers(ctx context.Context, c client.Reader, receivers []builtin) (string, error) {
	for _, b := range receivers {
		if pending, err := checkReceiver(ctx, c, b, nil); pending != "" || err != nil {
			return pending, err
		}
	}
	return "", nil
}

func checkReceiver(ctx context.Context, c client.Reader, b builtin, declared *access.RequiredReceiver) (string, error) {
	key := client.ObjectKey{Namespace: b.namespace, Name: b.deployment}
	var owner client.Object
	var template core.PodTemplateSpec
	var selector *metav1.LabelSelector
	var ready bool
	kind := "Deployment"
	if declared != nil {
		kind = declared.Workload.Kind
	} else if b.service == "files-desktop" {
		kind = "DaemonSet"
	}
	switch kind {
	case "StatefulSet":
		var sts apps.StatefulSet
		if err := c.Get(ctx, key, &sts); err != nil {
			return key.String(), err
		}
		owner, template, selector = &sts, sts.Spec.Template, sts.Spec.Selector
		ready = rolloutReady(sts.Generation, sts.Status.ObservedGeneration, sts.Spec.Replicas, sts.Status.UpdatedReplicas, sts.Status.ReadyReplicas) && sts.Status.UpdateRevision == sts.Status.CurrentRevision
	case "DaemonSet":
		var ds apps.DaemonSet
		if err := c.Get(ctx, key, &ds); err != nil {
			return key.String(), err
		}
		owner, template, selector = &ds, ds.Spec.Template, ds.Spec.Selector
		ready = rolloutReady(ds.Generation, ds.Status.ObservedGeneration, &ds.Status.DesiredNumberScheduled, ds.Status.UpdatedNumberScheduled, ds.Status.NumberReady)
	case "Deployment":
		var d apps.Deployment
		if err := c.Get(ctx, key, &d); err != nil {
			return key.String(), err
		}
		owner, template, selector = &d, d.Spec.Template, d.Spec.Selector
		ready = d.Status.Replicas <= d.Status.UpdatedReplicas && rolloutReady(d.Generation, d.Status.ObservedGeneration, d.Spec.Replicas, d.Status.UpdatedReplicas, d.Status.ReadyReplicas)
	}
	if owner == nil || owner.GetUID() == "" || owner.GetDeletionTimestamp() != nil || !ready {
		return key.String(), nil
	}
	if template.Spec.ServiceAccountName != b.account || template.Annotations["linkerd.io/inject"] != "enabled" || selector == nil || len(selector.MatchLabels) == 0 {
		return key.String(), fmt.Errorf("unexpected receiver identity")
	}
	key.Name = b.service
	var service core.Service
	if err := c.Get(ctx, key, &service); err != nil {
		return key.String(), err
	}
	expected := maps.Clone(selector.MatchLabels)
	if declared != nil || b.service == "files-desktop" || b.service == "market-desktop" || b.service == "integration-api" {
		expected["linkerd.io/control-plane-ns"] = "os-mesh"
	}
	port := intstr.FromInt32(b.target)
	if declared != nil {
		port = declared.TargetPort
		n, err := access.ContainerPort(template.Spec.Containers, port)
		if err != nil {
			return key.String(), err
		}
		b.target = n
	} else if b.service == "integration-api" {
		port = intstr.FromString("http")
	}
	// The initial Wizard chart exposes its HTTP listener on node port 30180.
	wizardNodePort := b.service == "wizard" && service.Spec.Type == core.ServiceTypeNodePort
	if service.UID == "" || service.DeletionTimestamp != nil || service.Spec.Type != core.ServiceTypeClusterIP && !wizardNodePort || service.Spec.PublishNotReadyAddresses || !maps.Equal(service.Spec.Selector, expected) || !slices.ContainsFunc(service.Spec.Ports, func(p core.ServicePort) bool {
		return (declared == nil || declared.PortName == p.Name) && p.Protocol == core.ProtocolTCP && p.Port == b.port && p.TargetPort == port && (!wizardNodePort || p.NodePort == 30180)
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
	pods := map[types.UID]*core.Pod{}
	if declared != nil {
		for _, slice := range endpoints.Items {
			if slice.DeletionTimestamp != nil || len(slice.Endpoints) == 0 {
				continue
			}
			if !slices.ContainsFunc(slice.Ports, func(p discovery.EndpointPort) bool {
				return p.Name != nil && *p.Name == declared.PortName && p.Port != nil && *p.Port == b.target && p.Protocol != nil && *p.Protocol == core.ProtocolTCP
			}) {
				return key.String(), fmt.Errorf("inconsistent endpoint port")
			}
		}
	}
	ok, err := receiverReady(ctx, c, owner, b.account, &service, b.target, endpoints.Items, pods)
	if err != nil || !ok {
		return key.String(), err
	}
	if declared != nil {
		for _, pod := range pods {
			n, e := access.ContainerPort(pod.Spec.Containers, port)
			if e != nil || n != b.target {
				return key.String(), fmt.Errorf("inconsistent backend listener")
			}
		}
	}
	return "", nil
}

func receiverReady(ctx context.Context, c client.Reader, server client.Object, account string, svc *core.Service, port int32, endpoints []discovery.EndpointSlice, pods map[types.UID]*core.Pod) (bool, error) {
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
				if owner == nil || owner.UID == "" || pod.Spec.ServiceAccountName != account || pod.Labels["linkerd.io/control-plane-ns"] != "os-mesh" || !slices.ContainsFunc(pod.Status.ContainerStatuses, func(s core.ContainerStatus) bool { return s.Name == "linkerd-proxy" && s.Ready }) && !slices.ContainsFunc(pod.Status.InitContainerStatuses, func(s core.ContainerStatus) bool { return s.Name == "linkerd-proxy" && s.Ready }) {
					return false, fmt.Errorf("unexpected receiver workload")
				}
				if _, stateful := server.(*apps.StatefulSet); stateful {
					if owner.Kind != "StatefulSet" || !metav1.IsControlledBy(pod, server) {
						return false, fmt.Errorf("unexpected receiver statefulset")
					}
				} else if _, daemon := server.(*apps.DaemonSet); daemon {
					if owner.Kind != "DaemonSet" || !metav1.IsControlledBy(pod, server) {
						return false, fmt.Errorf("unexpected receiver daemonset")
					}
				} else {
					if owner.Kind != "ReplicaSet" {
						return false, fmt.Errorf("unexpected receiver controller")
					}
					var rs apps.ReplicaSet
					if err := c.Get(ctx, client.ObjectKey{Namespace: svc.Namespace, Name: owner.Name}, &rs); err != nil {
						return false, err
					}
					if rs.UID != owner.UID || !metav1.IsControlledBy(&rs, server) {
						return false, fmt.Errorf("unexpected receiver deployment")
					}
					if rs.DeletionTimestamp != nil {
						return false, nil
					}
				}
				if pod.DeletionTimestamp != nil || pod.Status.Phase != core.PodRunning || !slices.ContainsFunc(pod.Status.Conditions, func(cond core.PodCondition) bool {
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

func rolloutReady(generation, observed int64, replicas *int32, updated, ready int32) bool {
	want := int32(1)
	if replicas != nil {
		want = *replicas
	}
	return observed >= generation && want > 0 && updated >= want && ready >= want
}
