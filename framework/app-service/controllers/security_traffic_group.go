package controllers

import (
	"context"
	"fmt"
	"k8s.io/klog/v2"
	"slices"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

var kubernetesAPIKey = client.ObjectKey{Namespace: security.KubernetesAPINamespace, Name: security.KubernetesAPIName}

func trafficGroupNetworkPolicyRequests(_ context.Context, obj client.Object) []reconcile.Request {
	key := client.ObjectKeyFromObject(obj)
	if pod, ok := obj.(*corev1.Pod); ok {
		if security.IsL4HostNetworkPod(pod) {
			return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: "os-gateway"}}}
		}
		if security.IsHeadscaleBootstrapPod(pod) {
			return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: "os-network"}}}
		}
		return nil
	}
	var namespaces []string
	if key == kubernetesAPIKey {
		namespaces = security.KubernetesAPIPolicyNamespaces()
	} else if _, ok := obj.(*corev1.Service); ok {
		namespaces = security.PlatformTrafficNamespaces(key)
		if key.Name == "wizard" && catalog.WizardNamespace(key.Namespace) && !slices.Contains(namespaces, key.Namespace) {
			namespaces = append(namespaces, key.Namespace)
		}
	}
	requests := make([]reconcile.Request, 0, len(namespaces))
	for _, namespace := range namespaces {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Name: namespace}})
	}
	return requests
}

func watchTrafficGroupNetworkPolicySources(c controller.Controller, sourceCache cache.Cache) error {
	requestsFor := func(ctx context.Context, obj client.Object) []reconcile.Request {
		requests := trafficGroupNetworkPolicyRequests(ctx, obj)
		key := client.ObjectKeyFromObject(obj)
		if key != kubernetesAPIKey && key != security.BackupBackendService && key != security.KvrocksBackendService && key != security.NATSBackendService && key != security.CitusBackendService {
			return requests
		}
		var namespaces corev1.NamespaceList
		if err := sourceCache.List(ctx, &namespaces); err != nil {
			klog.Errorf("list tenant namespaces for platform Service policy refresh: %v", err)
			return requests
		}
		for _, ns := range namespaces.Items {
			if tenant, _ := security.IsUserInternalNamespaces(ns.Name); !tenant || !ns.DeletionTimestamp.IsZero() {
				continue
			}
			if (key == security.BackupBackendService || key == security.NATSBackendService || key == security.CitusBackendService) && !security.IsUserSpaceNamespaces(ns.Name) {
				continue
			}
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Name: ns.Name}})
		}
		return requests
	}
	for _, obj := range []client.Object{&corev1.Service{}, &corev1.Endpoints{}, &corev1.Pod{}} {
		if err := c.Watch(source.Kind(sourceCache, obj, handler.EnqueueRequestsFromMapFunc(requestsFor))); err != nil {
			return err
		}
	}
	return nil
}

func (r *NetworkPolicyReconciler) reconcilePlatformDependencies(ctx context.Context, namespace string) error {
	if slices.Contains(security.KubernetesAPIPolicyNamespaces(), namespace) {
		var service corev1.Service
		if err := r.Get(ctx, kubernetesAPIKey, &service); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("read Kubernetes API Service: %w", err)
		}
		var endpoints corev1.Endpoints
		if err := r.Get(ctx, kubernetesAPIKey, &endpoints); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("read Kubernetes API Endpoints: %w", err)
		}
		for _, policy := range security.ControlPlaneIngress(namespace, &service, &endpoints) {
			policy.Labels[catalog.PolicyClassLabel] = "control-plane"
			if err := r.upsertNetworkPolicy(ctx, &policy); err != nil {
				return fmt.Errorf("reconcile NetworkPolicy %s/%s: %w", namespace, policy.Name, err)
			}
		}
	}
	services := make(map[client.ObjectKey]*corev1.Service)
	for _, key := range security.PlatformTrafficServices(namespace) {
		var service corev1.Service
		if err := r.Get(ctx, key, &service); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("read platform Service %s: %w", key, err)
		}
		services[key] = &service
	}
	if namespace == security.KvrocksBackendService.Namespace {
		var tenantServices corev1.ServiceList
		if err := r.List(ctx, &tenantServices); err != nil {
			return fmt.Errorf("list Services for %s tenant dependencies: %w", namespace, err)
		}
		for i := range tenantServices.Items {
			service := &tenantServices.Items[i]
			key := client.ObjectKeyFromObject(service)
			if security.IsTenantFSNotifyService(key) {
				services[key] = service
			}
		}
	}
	// Keep service validation and the accepted reader authorization in the
	// same decision. Missing L7 withdraws the existing ingress on the next pass.
	if namespace == "os-protected" && r.RetireTenantProxy {
		objects, err := r.meshSources(ctx, namespace)
		if err != nil {
			return err
		}
		if !catalog.IntegrationSecretsReady(objects) {
			delete(services, client.ObjectKey{Namespace: namespace, Name: "infisical-integration-reader"})
		}
	}
	policies := security.PlatformIngress(namespace, services)
	if namespace == "os-gateway" {
		var l4Pods corev1.PodList
		if err := r.List(ctx, &l4Pods, client.InNamespace("os-network"),
			client.MatchingLabels{"app": "l4-bfl-proxy", "tier": "bfl"}); err != nil {
			return fmt.Errorf("list L4 hostNetwork Pods: %w", err)
		}
		policies = append(policies, security.L4HostNetworkIngressPolicy(l4Pods.Items))
	}
	if namespace == "os-network" {
		var tailscalePods corev1.PodList
		if err := r.List(ctx, &tailscalePods, client.InNamespace(namespace), client.MatchingLabels{"app": "tailscale"}); err != nil {
			return fmt.Errorf("list Tailscale bootstrap Pods: %w", err)
		}
		policies = append(policies, security.HeadscaleHostIngress(tailscalePods.Items))
	}
	for _, policy := range policies {
		policy.Labels[catalog.PolicyClassLabel] = "platform-dependency"
		security.RestrictPlatformHTTPIngress(&policy)
		if err := r.upsertNetworkPolicy(ctx, &policy); err != nil {
			return fmt.Errorf("reconcile NetworkPolicy %s/%s: %w", namespace, policy.Name, err)
		}
	}
	return nil
}
