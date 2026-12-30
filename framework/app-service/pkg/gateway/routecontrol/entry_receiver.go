package routecontrol

import (
	"context"
	"fmt"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"maps"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"slices"
)

// Fixed platform receivers are independent of Helm application enrollment.
type entryReceiver struct {
	deployment, account, app string
	target                   int32
}

var entryReceivers = map[string]entryReceiver{
	"dashboard-service":   {"olares-app-deployment", "system-frontend", "olares-app", 81},
	"control-hub-service": {"olares-app-deployment", "system-frontend", "olares-app", 82},
	"headscale-svc":       {"olares-app-deployment", "system-frontend", "olares-app", 85},
	"settings-service":    {"olares-app-deployment", "system-frontend", "olares-app", 86},
	"files-fe-service":    {"olares-app-deployment", "system-frontend", "olares-app", 88},
	"vault-service":       {"olares-app-deployment", "system-frontend", "olares-app", 89},
	"appstore-fe-service": {"olares-app-deployment", "system-frontend", "olares-app", 90},
	"share-fe-service":    {"olares-app-deployment", "system-frontend", "olares-app", 92},

	"wizard":          {"wizard", "bfl-wizard", "wizard", 80},
	"authelia-svc":    {"authelia-deployment", "bfl-login", "authelia", 80},
	"edge-desktop":    {"olares-app-deployment", "system-frontend", "olares-app", 91},
	"profile-service": {"olares-app-deployment", "system-frontend", "olares-app", 8090},
	authBackend:       {authBackend, authBackend, authBackend, 9091},
}

func readyReceiver(ctx context.Context, c client.Reader, ns, service string, port int32) (types.UID, error) {
	want, ok := entryReceivers[service]
	if !ok {
		return "", fmt.Errorf("unknown Entry receiver")
	}
	var svc core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: service}, &svc); err != nil {
		return "", err
	}
	var d apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: want.deployment}, &d); err != nil {
		return "", err
	}
	if service == "profile-service" && port == 80 {
		want.target = 83
	}
	if want.account == "system-frontend" && (d.Labels["applications.app.bytetrade.io/name"] != "olares-app" || d.Labels["applications.app.bytetrade.io/owner"] == "" || "user-space-"+d.Labels["applications.app.bytetrade.io/owner"] != ns) {
		return "", fmt.Errorf("invalid system frontend owner")
	}
	tpl := d.Spec.Template
	selector := map[string]string{"app": want.app}
	wizardPort := service == "wizard" && svc.Spec.Type == core.ServiceTypeNodePort && svc.Spec.ExternalTrafficPolicy == core.ServiceExternalTrafficPolicyCluster && len(svc.Spec.Ports) == 1 && svc.Spec.Ports[0].NodePort == 30180 && svc.Annotations["access.olares.io/wizard-entry"] != ""
	if d.UID == "" || d.DeletionTimestamp != nil || tpl.Spec.ServiceAccountName != want.account || tpl.Annotations["linkerd.io/inject"] != "enabled" || tpl.Labels["app"] != want.app ||
		svc.UID == "" || svc.DeletionTimestamp != nil || (svc.Spec.Type != core.ServiceTypeClusterIP && !wizardPort) || svc.Spec.PublishNotReadyAddresses || len(svc.Spec.ExternalIPs) > 0 || !maps.Equal(svc.Spec.Selector, selector) ||
		!slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool {
			return p.Port == port && p.Protocol == core.ProtocolTCP && p.TargetPort == intstr.FromInt32(want.target)
		}) {
		return "", fmt.Errorf("unexpected Entry receiver %s/%s", ns, service)
	}
	if d.Generation <= 0 || d.Generation != d.Status.ObservedGeneration || d.Status.AvailableReplicas < 1 || d.Status.UpdatedReplicas < 1 {
		return "", fmt.Errorf("deployment not ready")
	}
	var endpoints discovery.EndpointSliceList
	if err := c.List(ctx, &endpoints, client.InNamespace(ns), client.MatchingLabels{discovery.LabelServiceName: service}); err != nil {
		return "", err
	}
	usable := false
	for _, slice := range endpoints.Items {
		if slice.DeletionTimestamp != nil {
			continue
		}
		if !metav1.IsControlledBy(&slice, &svc) || !slices.ContainsFunc(slice.Ports, func(p discovery.EndpointPort) bool {
			return ptr.Deref(p.Port, 0) == want.target && ptr.Deref(p.Protocol, core.ProtocolTCP) == core.ProtocolTCP
		}) {
			return "", fmt.Errorf("unbound endpoint slice")
		}
		for _, ep := range slice.Endpoints {
			if ptr.Deref(ep.Conditions.Terminating, false) || !ptr.Deref(ep.Conditions.Ready, false) {
				continue
			}
			ref := ep.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.UID == "" || ref.Namespace != ns || len(ep.Addresses) == 0 {
				return "", fmt.Errorf("invalid endpoint")
			}
			var pod core.Pod
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: ref.Name}, &pod); err != nil {
				return "", err
			}
			rs := metav1.GetControllerOf(&pod)
			if pod.UID != ref.UID || pod.DeletionTimestamp != nil || pod.Labels["app"] != want.app || pod.Labels["linkerd.io/control-plane-ns"] != "os-mesh" || pod.Spec.ServiceAccountName != want.account || rs == nil || rs.Kind != "ReplicaSet" || rs.UID == "" {
				return "", fmt.Errorf("unverified endpoint identity")
			}
			for _, addr := range ep.Addresses {
				if !slices.ContainsFunc(pod.Status.PodIPs, func(ip core.PodIP) bool { return ip.IP == addr }) {
					return "", fmt.Errorf("endpoint IP mismatch")
				}
			}
			var replica apps.ReplicaSet
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: rs.Name}, &replica); err != nil {
				return "", err
			}
			if replica.UID != rs.UID || replica.DeletionTimestamp != nil || !metav1.IsControlledBy(&replica, &d) {
				return "", fmt.Errorf("wrong endpoint deployment")
			}
			usable = true
		}
	}
	if !usable {
		return "", fmt.Errorf("no ready endpoints")
	}
	return svc.UID, nil
}
