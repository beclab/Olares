package security

import (
	"maps"
	"slices"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Do not let an additive namespace rule bypass the installer Pod selector
// on the Chart repository transport.
var excludeStrictMarket = metav1.LabelSelectorRequirement{
	Key:      "traffic.olares.io/market-backend-mtls",
	Operator: metav1.LabelSelectorOpNotIn,
	Values:   []string{"required"},
}

var excludeStrictAuthBackend = metav1.LabelSelectorRequirement{
	Key:      "traffic.olares.io/auth-backend-http",
	Operator: metav1.LabelSelectorOpNotIn,
	Values:   []string{"strict"},
}

type platformWorkload struct {
	namespace string
	selector  map[string]string
}

type platformServiceFlow struct {
	name        string
	from        platformWorkload
	service     types.NamespacedName
	to          map[string]string
	servicePort int32
	targetPort  int32
	targetName  string
}

var (
	natsPods            = map[string]string{"app.kubernetes.io/name": "nats", "app.kubernetes.io/instance": "nats", "app.kubernetes.io/component": "nats"}
	citusPods           = map[string]string{"app": "citus", "app.kubernetes.io/name": "citus"}
	kvrocksPods         = map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"}
	envoyControllerPods = map[string]string{"control-plane": "envoy-gateway", "app.kubernetes.io/name": "gateway-helm", "app.kubernetes.io/instance": "app-gateway-eg"}
	platformAuthelia    = platformWorkload{"os-framework", map[string]string{"app": "authelia-backend", "traffic.olares.io/platform-mesh": "true"}}
	platformVault       = platformWorkload{"os-framework", map[string]string{"app": "vault-server", platformMeshControlPlaneLabel: "os-mesh"}}
	platformFiles       = platformWorkload{"os-framework", map[string]string{"app": "files", "traffic.olares.io/platform-mesh": "true", platformMeshControlPlaneLabel: MeshControlPlaneNamespace}}
	platformIntegration = platformWorkload{"os-protected", map[string]string{"app": "integration", "traffic.olares.io/platform-mesh": "true", platformMeshControlPlaneLabel: MeshControlPlaneNamespace}}
	platformMonitoring  = platformWorkload{"os-framework", map[string]string{"app": "monitoring-server", "traffic.olares.io/platform-mesh": "true", platformMeshControlPlaneLabel: MeshControlPlaneNamespace}}
	entryProbeCaller    = platformWorkload{"os-framework", map[string]string{"tier": "app-service", platformMeshControlPlaneLabel: "os-mesh"}}
	bflPods             = map[string]string{"tier": "bfl"}
)

var integrationAPIService = types.NamespacedName{Namespace: "os-protected", Name: "integration-api"}

// BackupBackendService identifies the optional Backup API watched for BFL egress.
var BackupBackendService = types.NamespacedName{Namespace: "os-framework", Name: "backup-server"}

// KvrocksBackendService serves both platform and per-tenant FSNotify clients.
var KvrocksBackendService = types.NamespacedName{Namespace: "os-platform", Name: "redis-cluster-proxy"}

// NATSBackendService and CitusBackendService are shared dependencies of tenant frontends.
var CitusBackendService = types.NamespacedName{Namespace: "os-platform", Name: "citus-headless"}
var NATSBackendService = types.NamespacedName{Namespace: "os-platform", Name: "nats"}

func gatewayDataPlanePods(gateway string) map[string]string {
	return map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name":      gateway,
		"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
		"app.kubernetes.io/component":                    "proxy",
		"app.kubernetes.io/managed-by":                   "envoy-gateway",
		"app.kubernetes.io/name":                         "envoy",
	}
}

func workload(namespace, key, value string) platformWorkload {
	return platformWorkload{namespace, map[string]string{key: value}}
}

func transportFlows(group string, direct bool) []platformServiceFlow {
	rows := rules.TransportFlows(group, direct)
	result := make([]platformServiceFlow, 0, len(rows))
	for _, f := range rows {
		target := types.NamespacedName{Namespace: f.Target.Namespace, Name: f.Target.Service}
		result = append(result, platformServiceFlow{f.Name, platformWorkload{f.Caller.Namespace, f.Caller.Selector}, target, f.Target.Selector, f.Target.Port, f.Target.TargetPort, f.Target.PortName})
	}
	return result
}

var platformServiceFlows = rules.Derived(func() []platformServiceFlow {
	return append(middlewareClientFlows(), transportFlows("platform", false)...)
})

func middlewareClientFlows() []platformServiceFlow {
	selectors := map[string]map[string]string{"nats": natsPods, "citus-headless": citusPods, "redis-cluster-proxy": kvrocksPods}
	var flows []platformServiceFlow
	for _, b := range catalog.MiddlewareServices() {
		for _, c := range b.Callers {
			flows = append(flows, platformServiceFlow{c.Flow, workload(c.Namespace, c.Label, c.Value),
				types.NamespacedName{Namespace: "os-platform", Name: b.Service}, selectors[b.Service], b.Port, b.TargetPort, b.NamedTarget})
		}
	}
	return flows
}

// Legacy proxy services are limited to the original release enrollment.
func legacyProxyFlows(group string) []platformServiceFlow {
	var flows []platformServiceFlow
	for _, s := range rules.LegacyProxyServices(group) {
		flows = append(flows, platformServiceFlow{service: types.NamespacedName{Namespace: s.Namespace, Name: s.Service}, to: s.Selector, servicePort: s.Port, targetPort: s.TargetPort, targetName: s.PortName})
	}
	return flows
}

var (
	systemServerNativeFlows    = rules.Derived(func() []platformServiceFlow { return legacyProxyFlows("native") })
	systemServerVaultFlow      = rules.Derived(func() platformServiceFlow { return legacyProxyFlows("vault")[0] })
	systemServerAutheliaFlow   = rules.Derived(func() platformServiceFlow { return legacyProxyFlows("auth")[0] })
	systemServerFilesFlow      = rules.Derived(func() platformServiceFlow { return legacyProxyFlows("files")[0] })
	systemServerMarketFlow     = rules.Derived(func() platformServiceFlow { return legacyProxyFlows("market")[0] })
	systemServerMonitoringFlow = rules.Derived(func() platformServiceFlow { return legacyProxyFlows("monitoring")[0] })
)

var (
	kubeSphereAPI           = types.NamespacedName{Namespace: "kubesphere-system", Name: "ks-apiserver"}
	kubeSphereAPIPods       = map[string]string{"app": "ks-apiserver", "tier": "backend"}
	prometheusService       = types.NamespacedName{Namespace: "kubesphere-monitoring-system", Name: "prometheus-operated"}
	prometheusPods          = map[string]string{"app.kubernetes.io/component": "prometheus", "app.kubernetes.io/instance": "k8s", "app.kubernetes.io/name": "prometheus", "app.kubernetes.io/part-of": "kube-prometheus"}
	kubeStateMetricsService = types.NamespacedName{Namespace: prometheusService.Namespace, Name: "kube-state-metrics"}
	kubeStateMetricsPods    = map[string]string{"app.kubernetes.io/component": "exporter", "app.kubernetes.io/name": "kube-state-metrics", "app.kubernetes.io/part-of": "kube-prometheus"}
)

const (
	monitoringKubeSphereFlowName    = "monitoring-kubesphere"
	appServiceKubeSphereFlowName    = "app-service-kubesphere"
	kubeSpherePrometheusFlowName    = "kubesphere-prometheus"
	appServicePrometheusFlowName    = "app-service-prometheus"
	prometheusKubeStateMainFlowName = "prometheus-kube-state-main"
	prometheusKubeStateSelfFlowName = "prometheus-kube-state-self"
)

var specialFlows = rules.Derived(func() []platformServiceFlow { return transportFlows("special", false) })
var appServiceChartRepository = rules.Derived(func() platformServiceFlow {
	return requireTransportFlow(specialFlows(), "app-service-chart-repository")
})
var taprHTTP = rules.Derived(func() platformServiceFlow { return requireTransportFlow(specialFlows(), "tapr-http") })
var infisicalVault = rules.Derived(func() platformServiceFlow { return requireTransportFlow(specialFlows(), "infisical-user-events") })

func requireTransportFlow(flows []platformServiceFlow, name string) platformServiceFlow {
	for _, f := range flows {
		if f.name == name {
			return f
		}
	}
	panic("missing built-in transport flow: " + name)
}

const systemServerBFLFlowName = "systemserver-bfl-apps"

const (
	platformMeshControlPlaneLabel     = "linkerd.io/control-plane-ns"
	autheliaBFLFlowName               = "authelia-bfl"
	systemServerAutheliaIngressName   = "olares-platform-systemserver-authelia-ingress"
	systemServerVaultIngressName      = "olares-platform-systemserver-vault-ingress"
	systemServerMarketIngressName     = "olares-platform-systemserver-market-ingress"
	systemServerMonitoringIngressName = "olares-platform-systemserver-monitoring-ingress"
	systemServerFilesIngressName      = "olares-platform-systemserver-files-ingress"
	tenantFSNotifyKvrocksIngressName  = "olares-platform-tenant-fsnotify-kvrocks-ingress"
	filesFSNotifyFlowName             = "files-fsnotify"
	integrationInfisicalFlowName      = "integration-infisical"
)

// IsTenantFSNotifyService identifies the Service shipped with the optional tenant FSNotify chart.
func IsTenantFSNotifyService(key types.NamespacedName) bool {
	return IsUserSystemNamespaces(key.Namespace) && key.Name == "fsnotify-svc"
}

// Reconcile only substitutes namespace names in these immutable contracts.
var tenantFlows = rules.Derived(func() []platformServiceFlow { return transportFlows("tenant", false) })
var directTenantFlows = rules.Derived(func() []platformServiceFlow { return transportFlows("tenant", true) })

func (flow platformServiceFlow) bindTenant(tenant string) platformServiceFlow {
	resolve := func(scope string) string {
		switch scope {
		case "tenant-space", "tenant-system":
			if tenant == "" {
				return ""
			}
			return "user-" + strings.TrimPrefix(scope, "tenant-") + "-" + tenant
		}
		return scope
	}
	flow.from.namespace = resolve(flow.from.namespace)
	flow.service.Namespace = resolve(flow.service.Namespace)
	return flow
}

func tenantFSNotifyKvrocksFlow(namespace string) platformServiceFlow {
	return requireTransportFlow(tenantFlows(), "tenant-fsnotify-kvrocks").bindTenant(strings.TrimPrefix(namespace, "user-system-"))
}

func autheliaBFLFlow(space string) platformServiceFlow {
	return tenantBFLFlow(space, autheliaBFLFlowName)
}
func autheliaBFLMeshFlow(space string) platformServiceFlow {
	return tenantBFLFlow(space, autheliaBFLFlowName+"-mesh")
}
func vaultBFLFlow(space string) platformServiceFlow { return tenantBFLFlow(space, "vault-bfl") }

func tenantBFLFlow(space, name string) platformServiceFlow {
	return requireTransportFlow(tenantFlows(), name).bindTenant(strings.TrimPrefix(space, "user-space-"))
}

func platformTrafficFlows(namespace string) []platformServiceFlow {
	return flowsForNamespace(namespace, false)
}

func flowsForNamespace(namespace string, direct bool) []platformServiceFlow {
	for _, prefix := range []string{"user-space-", "user-system-"} {
		if tenant, ok := strings.CutPrefix(namespace, prefix); ok && tenant != "" {
			templates := tenantFlows()
			if direct && prefix == "user-space-" {
				templates = directTenantFlows()
			}
			out := slices.Clone(templates)
			for i := range out {
				out[i] = out[i].bindTenant(tenant)
			}
			return out
		}
	}
	return platformServiceFlows()
}

// DirectTenantAuthService is the tenant login alias installed with the native receiver.
func DirectTenantAuthService(namespace string) types.NamespacedName {
	return types.NamespacedName{Namespace: namespace, Name: "authelia-backend-svc"}
}
func UsesDirectTenantAuth(svc *corev1.Service) bool {
	return svc != nil && IsUserSpaceNamespaces(svc.Namespace) && svc.Name == "authelia-backend-svc" && svc.DeletionTimestamp == nil &&
		svc.Spec.Type == corev1.ServiceTypeExternalName && svc.Spec.ExternalName == "authelia-backend.os-framework.svc.cluster.local"
}

func directPlatformFlows(namespace string) []platformServiceFlow {
	return flowsForNamespace(namespace, true)
}

func (flow platformServiceFlow) destination() (map[string]string, []netv1.NetworkPolicyPort) {
	rule := rules.FlowForwarding(flow.name)
	ports := []netv1.NetworkPolicyPort{tcpPort(flow.targetPort)}
	selector := maps.Clone(flow.to)
	maps.Copy(selector, rule.TargetLabels)
	if rule.Forwarding == "proxy" || rule.Forwarding == "native-and-proxy" {
		selector[platformMeshControlPlaneLabel] = MeshControlPlaneNamespace
		proxyPort := tcpPort(rules.ProxyPort())
		if rule.Forwarding == "proxy" {
			return selector, []netv1.NetworkPolicyPort{proxyPort}
		}
		ports = append(ports, proxyPort)
	}
	return selector, ports
}

func (flow platformServiceFlow) destinationSelector(labels map[string]string) metav1.LabelSelector {
	selector := metav1.LabelSelector{MatchLabels: labels}
	if rules.FlowForwarding(flow.name).Unmeshed {
		selector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: platformMeshControlPlaneLabel, Operator: metav1.LabelSelectorOpDoesNotExist}}
	}
	return selector
}

func PlatformTrafficServices(namespace string) []types.NamespacedName {
	var keys []types.NamespacedName
	if namespace == appServiceChartRepository().from.namespace {
		keys = append(keys, appServiceChartRepository().service, taprHTTP().service, infisicalVault().service, systemServerVaultFlow().service, systemServerFilesFlow().service, systemServerMarketFlow().service, systemServerMonitoringFlow().service)
	}
	flows := platformTrafficFlows(namespace)
	if IsUserSpaceNamespaces(namespace) {
		keys = append(keys, DirectTenantAuthService(namespace))
		flows = append(flows, directPlatformFlows(namespace)...)
	}
	for _, flow := range flows {
		if (flow.from.namespace == namespace || flow.service.Namespace == namespace) && !slices.Contains(keys, flow.service) {
			keys = append(keys, flow.service)
		}
	}
	return keys
}

// ActivePlatformTrafficServices lists the known upstream dependencies of the
// running workload snapshot being evaluated for first egress isolation.
func ActivePlatformTrafficServices(namespace string, pods []corev1.Pod) []types.NamespacedName {
	return ActiveTenantTrafficServices(namespace, pods, nil)
}
func ActiveTenantTrafficServices(namespace string, pods []corev1.Pod, alias *corev1.Service) []types.NamespacedName {
	var keys []types.NamespacedName
	flows := platformTrafficFlows(namespace)
	if UsesDirectTenantAuth(alias) {
		flows = directPlatformFlows(namespace)
	}
	for _, flow := range append(flows, infisicalVault()) {
		// Optional features reconcile their transport when their Services
		// appear without blocking the namespace's first egress enrollment.
		if flow.service == BackupBackendService {
			continue
		}
		switch flow.name {
		case filesFSNotifyFlowName, "app-service-hami-dashboard", "app-service-headscale-desktop":
			continue
		}
		if flow.from.namespace == namespace && !slices.Contains(keys, flow.service) &&
			slices.ContainsFunc(pods, func(pod corev1.Pod) bool {
				for k, v := range flow.from.selector {
					if pod.Labels[k] != v {
						return false
					}
				}
				return true
			}) {
			keys = append(keys, flow.service)
		}
	}
	if IsUserSystemNamespaces(namespace) && slices.ContainsFunc(pods, func(pod corev1.Pod) bool {
		return pod.Labels["app"] == "systemserver" && pod.Labels["traffic.olares.io/platform-mesh"] == "true"
	}) {
		keys = append(keys, types.NamespacedName{Namespace: "os-platform", Name: "citus-headless"}, infisicalVault().service)
		for _, flow := range systemServerNativeFlows() {
			keys = append(keys, flow.service)
		}
	}
	return keys
}

func PlatformTrafficNamespaces(service types.NamespacedName) []string {
	if IsTenantFSNotifyService(service) {
		return []string{KvrocksBackendService.Namespace}
	}
	if service == appServiceChartRepository().service {
		return []string{appServiceChartRepository().from.namespace}
	}
	if service == taprHTTP().service {
		return []string{taprHTTP().from.namespace}
	}
	if service == infisicalVault().service {
		return []string{infisicalVault().from.namespace}
	}
	if service == systemServerVaultFlow().service || service == systemServerFilesFlow().service ||
		service == systemServerMarketFlow().service || service == systemServerMonitoringFlow().service {
		return []string{service.Namespace}
	}
	var namespaces []string
	for _, flow := range platformTrafficFlows(service.Namespace) {
		if flow.service != service {
			continue
		}
		for _, namespace := range []string{flow.from.namespace, flow.service.Namespace} {
			if !slices.Contains(namespaces, namespace) {
				namespaces = append(namespaces, namespace)
			}
		}
	}
	return namespaces
}

func BuildPlatformTrafficPolicies(namespace string, services map[types.NamespacedName]*corev1.Service) []netv1.NetworkPolicy {
	return platformTrafficPolicies(namespace, services, true)
}

func PlatformIngress(namespace string, services map[types.NamespacedName]*corev1.Service) []netv1.NetworkPolicy {
	return platformTrafficPolicies(namespace, services, false)
}

func platformTrafficPolicies(namespace string, services map[types.NamespacedName]*corev1.Service, includeEgress bool) []netv1.NetworkPolicy {
	var policies []netv1.NetworkPolicy
	if namespace == lldapServiceKey.Namespace {
		policies = append(policies, lldapExistingCallersPolicy(services[lldapServiceKey]))
	}
	if namespace == KvrocksBackendService.Namespace {
		policies = append(policies, tenantFSNotifyKvrocksIngress(services))
	}
	if includeEgress && namespace == appServiceChartRepository().from.namespace {
		// The Market Helm chart owns ingress so this optional dependency
		// doesn't isolate Market before its strict rollout.
		policies = append(policies, appServiceChartRepository().egressPolicy(services[appServiceChartRepository().service]))
		policies = append(policies, taprHTTP().egressPolicy(services[taprHTTP().service]))
		policies = append(policies, infisicalVault().egressPolicy(services[infisicalVault().service]))
	}
	if namespace == platformAuthelia.namespace {
		autheliaPods := maps.Clone(platformAuthelia.selector)
		autheliaPods[platformMeshControlPlaneLabel] = MeshControlPlaneNamespace
		policies = append(policies,
			tenantSystemServerMeshIngress(systemServerAutheliaIngressName, systemServerAutheliaFlow(), services[systemServerAutheliaFlow().service], metav1.LabelSelector{
				MatchLabels: autheliaPods, MatchExpressions: []metav1.LabelSelectorRequirement{excludeStrictAuthBackend},
			}),
			tenantSystemServerMeshIngress(systemServerVaultIngressName, systemServerVaultFlow(), services[systemServerVaultFlow().service], metav1.LabelSelector{
				MatchLabels: maps.Clone(platformVault.selector),
			}),
			tenantSystemServerMeshIngress(systemServerFilesIngressName, systemServerFilesFlow(), services[systemServerFilesFlow().service], metav1.LabelSelector{
				MatchLabels: maps.Clone(platformFiles.selector),
			}),
			tenantSystemServerMeshIngress(systemServerMarketIngressName, systemServerMarketFlow(), services[systemServerMarketFlow().service], metav1.LabelSelector{
				MatchLabels:      map[string]string{"app": "appstore", platformMeshControlPlaneLabel: MeshControlPlaneNamespace, "traffic.olares.io/platform-mesh": "true"},
				MatchExpressions: []metav1.LabelSelectorRequirement{excludeStrictMarket},
			}),
			tenantSystemServerMeshIngress(systemServerMonitoringIngressName, systemServerMonitoringFlow(), services[systemServerMonitoringFlow().service], metav1.LabelSelector{
				MatchLabels: maps.Clone(platformMonitoring.selector),
			}),
		)
	}
	if includeEgress && namespace == platformAuthelia.namespace {
		// Platform callers use BFL in multiple tenants. Rebuild the source
		// policies from the Service inventory so stale grants are withdrawn.
		var spaces []string
		for key := range services {
			if key.Name == "bfl" && IsUserSpaceNamespaces(key.Namespace) {
				spaces = append(spaces, key.Namespace)
			}
		}
		slices.Sort(spaces)
		for _, buildFlow := range []func(string) platformServiceFlow{autheliaBFLFlow, autheliaBFLMeshFlow, vaultBFLFlow} {
			out := buildFlow("").egressPolicy(nil)
			for _, space := range spaces {
				flow := buildFlow(space)
				out.Spec.Egress = append(out.Spec.Egress, flow.egressRules(services[flow.service])...)
			}
			policies = append(policies, out)
		}
	}
	flows := platformTrafficFlows(namespace)
	if UsesDirectTenantAuth(services[DirectTenantAuthService(namespace)]) {
		flows = directPlatformFlows(namespace)
	}
	for _, flow := range flows {
		service := services[flow.service]
		if includeEgress && namespace == flow.from.namespace {
			policies = append(policies, flow.egressPolicy(service))
		}
		ingressName := "olares-platform-" + flow.name + "-ingress"
		if namespace == flow.service.Namespace && (includeEgress || !catalog.IsRetiredMiddlewareName(ingressName)) {
			destination, ports := flow.destination()
			policy := netv1.NetworkPolicy{
				ObjectMeta: npMeta(ingressName, namespace),
				Spec: netv1.NetworkPolicySpec{
					PodSelector: flow.destinationSelector(destination),
					PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
				},
			}
			if flow.matchesService(service) {
				policy.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{
					From:  []netv1.NetworkPolicyPeer{platformPeer(flow.from.namespace, flow.from.selector)},
					Ports: ports,
				}}
			}
			policies = append(policies, policy)
		}
		if flow.name == "desktop-bfl" && namespace == flow.from.namespace {
			out, in := unmeshedDesktopBFLPolicies(flow, service)
			if includeEgress {
				policies = append(policies, out)
			}
			policies = append(policies, in)
		}
	}
	if tenant, ok := strings.CutPrefix(namespace, "user-system-"); includeEgress && ok && tenant != "" {
		policies = append(policies, systemServerCitusEgress(namespace))
	}
	return policies
}

func tenantFSNotifyKvrocksIngress(services map[types.NamespacedName]*corev1.Service) netv1.NetworkPolicy {
	flow := tenantFSNotifyKvrocksFlow("")
	policy := netv1.NetworkPolicy{
		ObjectMeta: npMeta(tenantFSNotifyKvrocksIngressName, flow.service.Namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: flow.to},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		},
	}
	if !flow.matchesService(services[flow.service]) {
		return policy
	}
	var namespaces []string
	for key, service := range services {
		if !IsTenantFSNotifyService(key) {
			continue
		}
		caller := platformServiceFlow{service: key, to: flow.from.selector, servicePort: 5079, targetPort: 5079}
		if caller.matchesService(service) {
			namespaces = append(namespaces, key.Namespace)
		}
	}
	if len(namespaces) == 0 {
		return policy
	}
	slices.Sort(namespaces)
	from := make([]netv1.NetworkPolicyPeer, 0, len(namespaces))
	for _, namespace := range namespaces {
		peer := platformPeer(namespace, flow.from.selector)
		peer.NamespaceSelector.MatchLabels[NamespaceTypeLabel] = Internal
		peer.NamespaceSelector.MatchLabels[NamespaceOwnerLabel] = strings.TrimPrefix(namespace, "user-system-")
		from = append(from, peer)
	}
	policy.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{From: from, Ports: []netv1.NetworkPolicyPort{tcpPort(flow.targetPort)}}}
	return policy
}

func tenantSystemServerMeshIngress(name string, flow platformServiceFlow, service *corev1.Service, target metav1.LabelSelector) netv1.NetworkPolicy {
	policy := netv1.NetworkPolicy{
		ObjectMeta: npMeta(name, flow.service.Namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: target,
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		},
	}
	if flow.matchesService(service) {
		policy.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{
			From: []netv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{
					MatchLabels:      map[string]string{NamespaceTypeLabel: Internal},
					MatchExpressions: []metav1.LabelSelectorRequirement{{Key: NamespaceOwnerLabel, Operator: metav1.LabelSelectorOpExists}},
				},
				PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
					"app": "systemserver", "traffic.olares.io/platform-mesh": "true", platformMeshControlPlaneLabel: MeshControlPlaneNamespace,
				}},
			}},
			Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
		}}
	}
	return policy
}

// Desktop still uses the BFL API on installations where BFL has not enrolled
// in Linkerd. Only allow the verified API target port on those BFL Pods.
func unmeshedDesktopBFLPolicies(flow platformServiceFlow, service *corev1.Service) (netv1.NetworkPolicy, netv1.NetworkPolicy) {
	name, namespace := "olares-platform-desktop-bfl-unmeshed", flow.from.namespace
	source := metav1.LabelSelector{MatchLabels: flow.from.selector}
	target := metav1.LabelSelector{
		MatchLabels: flow.to,
		MatchExpressions: []metav1.LabelSelectorRequirement{{
			Key: platformMeshControlPlaneLabel, Operator: metav1.LabelSelectorOpDoesNotExist,
		}},
	}
	egress := netv1.NetworkPolicy{
		ObjectMeta: npMeta(name+"-egress", namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: source,
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
		},
	}
	ingress := netv1.NetworkPolicy{
		ObjectMeta: npMeta(name+"-ingress", namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: target,
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		},
	}
	if flow.matchesService(service) {
		targetPeer := platformPeer(namespace, flow.to)
		targetPeer.PodSelector = &target
		ports := []netv1.NetworkPolicyPort{tcpPort(flow.targetPort)}
		egress.Spec.Egress = []netv1.NetworkPolicyEgressRule{{To: []netv1.NetworkPolicyPeer{targetPeer}, Ports: ports}}
		ingress.Spec.Ingress = []netv1.NetworkPolicyIngressRule{{
			From: []netv1.NetworkPolicyPeer{platformPeer(namespace, flow.from.selector)}, Ports: ports,
		}}
	}
	return egress, ingress
}

func citusCoordinatorPods() map[string]string {
	coordinator := maps.Clone(citusPods)
	coordinator["statefulset.kubernetes.io/pod-name"] = "citus-0"
	return coordinator
}

// SystemServerCitusEgressRule permits native PostgreSQL traffic to the coordinator.
func SystemServerCitusEgressRule() netv1.NetworkPolicyEgressRule {
	return netv1.NetworkPolicyEgressRule{
		To:    []netv1.NetworkPolicyPeer{platformPeer("os-platform", citusCoordinatorPods())},
		Ports: []netv1.NetworkPolicyPort{tcpPort(5432)},
	}
}

func systemServerCitusEgress(namespace string) netv1.NetworkPolicy {
	systemServer := map[string]string{"app": "systemserver", "traffic.olares.io/platform-mesh": "true"}
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta("olares-platform-systemserver-citus-egress", namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: systemServer},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
			Egress:      []netv1.NetworkPolicyEgressRule{SystemServerCitusEgressRule()},
		},
	}
}

func (flow platformServiceFlow) egressPolicy(service *corev1.Service) netv1.NetworkPolicy {
	return netv1.NetworkPolicy{
		ObjectMeta: npMeta("olares-platform-"+flow.name+"-egress", flow.from.namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: flow.from.selector},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
			Egress:      flow.egressRules(service),
		},
	}
}

func (flow platformServiceFlow) egressRules(service *corev1.Service) []netv1.NetworkPolicyEgressRule {
	if !flow.matchesService(service) {
		return nil
	}
	podOnly := rules.FlowForwarding(flow.name).PodOnly
	destination, ports := flow.destination()
	peer := platformPeer(flow.service.Namespace, destination)
	selector := flow.destinationSelector(destination)
	peer.PodSelector = &selector
	rules := []netv1.NetworkPolicyEgressRule{{
		To:    []netv1.NetworkPolicyPeer{peer},
		Ports: ports,
	}}
	if podOnly {
		return rules
	}
	for _, addr := range serviceClusterIPs(service) {
		if cidr := exactIPCIDR(addr); cidr != "" {
			rules = append(rules, netv1.NetworkPolicyEgressRule{
				To:    []netv1.NetworkPolicyPeer{{IPBlock: &netv1.IPBlock{CIDR: cidr}}},
				Ports: []netv1.NetworkPolicyPort{tcpPort(flow.servicePort)},
			})
		}
	}
	return rules
}

func (flow platformServiceFlow) matchesService(service *corev1.Service) bool {
	serviceSelector := flow.to
	if flow.name == "desktop-citus" && (service == nil || service.Spec.ClusterIP != corev1.ClusterIPNone) {
		return false
	}
	if flow.service == prometheusService {
		// The operator's headless discovery Service has a shared selector.
		// Policies still target only the bundled k8s Prometheus instance.
		if service == nil || service.Spec.ClusterIP != corev1.ClusterIPNone {
			return false
		}
		serviceSelector = map[string]string{"app.kubernetes.io/name": "prometheus"}
	}
	if service == nil || service.Name != flow.service.Name || service.Namespace != flow.service.Namespace ||
		!service.DeletionTimestamp.IsZero() || service.Spec.Type != corev1.ServiceTypeClusterIP ||
		!maps.Equal(service.Spec.Selector, serviceSelector) {
		return false
	}
	requiresHTTP := flow.name == "app-service-files-lifecycle" || flow.name == integrationInfisicalFlowName || flow.service == integrationAPIService
	if (flow.name == filesFSNotifyFlowName || requiresHTTP) && exactIPCIDR(service.Spec.ClusterIP) == "" {
		return false
	}
	for _, port := range service.Spec.Ports {
		if port.Port != flow.servicePort || port.Protocol != corev1.ProtocolTCP {
			continue
		}
		if flow.name == filesFSNotifyFlowName && port.AppProtocol != nil {
			continue
		}
		if requiresHTTP && (port.AppProtocol == nil || *port.AppProtocol != "http") {
			continue
		}
		if catalog.MatchesTargetPort(port.TargetPort, flow.servicePort, flow.targetPort, flow.targetName) {
			return true
		}
	}
	return false
}

func platformPeer(namespace string, selector map[string]string) netv1.NetworkPolicyPeer {
	return netv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": namespace}},
		PodSelector:       &metav1.LabelSelector{MatchLabels: selector},
	}
}

func serviceClusterIPs(service *corev1.Service) []string { return catalog.ClusterIPs(service) }
func exactIPCIDR(address string) string                  { return catalog.ExactIPCIDR(address) }

const l4HostIngressName = "olares-platform-l4-host-ingress"

func IsL4HostNetworkPod(pod *corev1.Pod) bool {
	return pod != nil && pod.Namespace == "os-network" && pod.Spec.HostNetwork &&
		pod.Spec.ServiceAccountName == "os-network-internal" &&
		pod.Labels["app"] == "l4-bfl-proxy" && pod.Labels["tier"] == "bfl"
}

// A hostNetwork Pod can present its node IP to the CNI. On this path the
// listener's Entry client certificate is the workload authentication boundary.
func L4HostNetworkIngressPolicy(pods []corev1.Pod) netv1.NetworkPolicy {
	return hostNetworkIngressPolicy(l4HostIngressName, "os-gateway", gatewayDataPlanePods("app-gateway"),
		pods, IsL4HostNetworkPod, 8443, 9444)
}

func hostNetworkIngressPolicy(name, namespace string, selector map[string]string, pods []corev1.Pod,
	matches func(*corev1.Pod) bool, ports ...int32) netv1.NetworkPolicy {
	policy := netv1.NetworkPolicy{
		ObjectMeta: npMeta(name, namespace),
		Spec: netv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: selector},
			PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
		},
	}
	cidrs := make(map[string]struct{})
	for _, pod := range pods {
		if !matches(&pod) || !pod.DeletionTimestamp.IsZero() || pod.Spec.NodeName == "" {
			continue
		}
		for _, address := range append(slices.Clone(pod.Status.HostIPs), corev1.HostIP{IP: pod.Status.HostIP}) {
			if cidr := exactIPCIDR(address.IP); cidr != "" {
				cidrs[cidr] = struct{}{}
			}
		}
	}
	var peers []netv1.NetworkPolicyPeer
	for _, cidr := range slices.Sorted(maps.Keys(cidrs)) {
		peers = append(peers, netv1.NetworkPolicyPeer{IPBlock: &netv1.IPBlock{CIDR: cidr}})
	}
	if len(peers) > 0 {
		rule := netv1.NetworkPolicyIngressRule{From: peers}
		for _, port := range ports {
			rule.Ports = append(rule.Ports, tcpPort(port))
		}
		policy.Spec.Ingress = []netv1.NetworkPolicyIngressRule{rule}
	}
	return policy
}

// RestrictPlatformHTTPIngress applies to the per-workload transport inventory.
// DNS and apiserver webhooks use the separate control-plane dependency writer.
func RestrictPlatformHTTPIngress(policy *netv1.NetworkPolicy) {
	if len(policy.Spec.Ingress) == 0 || rules.NativeIngressAllowed(policy.Name) {
		return
	}
	var allowed []netv1.NetworkPolicyIngressRule
	if policy.Spec.PodSelector.MatchLabels[platformMeshControlPlaneLabel] == MeshControlPlaneNamespace {
		for _, rule := range policy.Spec.Ingress {
			proxy := slices.ContainsFunc(rule.Ports, func(p netv1.NetworkPolicyPort) bool {
				return p.Protocol != nil && *p.Protocol == corev1.ProtocolTCP && p.Port != nil && *p.Port == intstr.FromInt32(4143) && p.EndPort == nil
			})
			if !proxy {
				continue
			}
			var callers []netv1.NetworkPolicyPeer
			for _, peer := range rule.From {
				if peer.NamespaceSelector != nil && peer.PodSelector != nil && peer.PodSelector.MatchLabels[platformMeshControlPlaneLabel] == MeshControlPlaneNamespace {
					callers = append(callers, peer)
				}
			}
			if len(callers) > 0 {
				allowed = append(allowed, netv1.NetworkPolicyIngressRule{From: callers, Ports: []netv1.NetworkPolicyPort{tcpPort(4143)}})
			}
		}
	}
	policy.Spec.Ingress = allowed
}
