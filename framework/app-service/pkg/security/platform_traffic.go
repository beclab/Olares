package security

import (
	"maps"
	"slices"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// An additive namespace allow would let other os-internal Pods reach the
// Chart repository with the same Linkerd identity as app-service.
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

// GatewayBootstrapEgressRules must accompany the first route egress policy.
// Route policies already isolate the data plane before namespace-wide egress
// readiness can be established. Keep DNS, mesh discovery and xDS reachable in
// that same write so configuration updates can finish without that readiness.
func GatewayBootstrapEgressRules(dns, controller *corev1.Service) []netv1.NetworkPolicyEgressRule {
	rules := append([]netv1.NetworkPolicyEgressRule{CoreDNSEgressRule(dns)}, LinkerdBootstrapEgressRules()...)
	flow := platformServiceFlow{service: types.NamespacedName{Namespace: "os-gateway", Name: "envoy-gateway"},
		to: envoyControllerPods, servicePort: 18000, targetPort: 18000}
	if verified := flow.egressRules(controller); len(verified) > 0 {
		return append(rules, verified...)
	}
	// The fixed Pod peer is safe even while the Service is absent or invalid.
	// Service VIP grants require the same validation as platform traffic flows.
	return append(rules, netv1.NetworkPolicyEgressRule{
		To:    []netv1.NetworkPolicyPeer{platformPeer(flow.service.Namespace, flow.to)},
		Ports: []netv1.NetworkPolicyPort{tcpPort(18000)},
	})
}

func workload(namespace, key, value string) platformWorkload {
	return platformWorkload{namespace, map[string]string{key: value}}
}

// This inventory describes existing platform call sites. It does not infer
// permissions from an open port or from labels supplied by tenant workloads.
var platformServiceFlows = append(middlewareClientFlows(), []platformServiceFlow{
	{filesFSNotifyFlowName, platformFiles,
		types.NamespacedName{Namespace: "os-platform", Name: "fsnotify-svc"}, map[string]string{"app": "jfsnotify-proxy"}, 5079, 5079, ""},
	{filesIntegrationFlowName, platformFiles, types.NamespacedName{Namespace: "os-protected", Name: "integration-provider-svc"}, map[string]string{"app": "integration"}, 28080, 28080, ""},
	{integrationInfisicalFlowName, platformIntegration, types.NamespacedName{Namespace: "os-protected", Name: "infisical-integration-reader"}, map[string]string{"app": "infisical"}, 8080, 8080, ""},
	// Notifications reads the platform user directory during module initialization.
	{"notifications-directory", workload("os-framework", "app", "notifications-server"), types.NamespacedName{Namespace: "kubesphere-system", Name: "ks-apiserver"}, map[string]string{"app": "ks-apiserver", "tier": "backend"}, 80, 9090, ""},
	// KubeSphere and Prometheus start before Linkerd. Preserve their internal
	// monitoring transport separately from the tenant-facing mesh route.
	{monitoringKubeSphereFlowName, platformMonitoring, kubeSphereAPI, kubeSphereAPIPods, 80, 9090, ""},
	{appServiceKubeSphereFlowName, entryProbeCaller, kubeSphereAPI, kubeSphereAPIPods, 80, 9090, ""},
	{kubeSpherePrometheusFlowName, platformWorkload{kubeSphereAPI.Namespace, kubeSphereAPIPods}, prometheusService, prometheusPods, 9090, 9090, "web"},
	{appServicePrometheusFlowName, entryProbeCaller, prometheusService, prometheusPods, 9090, 9090, "web"},
	{prometheusKubeStateMainFlowName, platformWorkload{prometheusService.Namespace, prometheusPods}, kubeStateMetricsService, kubeStateMetricsPods, 8443, 8443, "https-main"},
	{prometheusKubeStateSelfFlowName, platformWorkload{prometheusService.Namespace, prometheusPods}, kubeStateMetricsService, kubeStateMetricsPods, 9443, 9443, "https-self"},
	{"vault-authelia", platformVault, types.NamespacedName{Namespace: "os-framework", Name: "authelia-backend"}, map[string]string{"app": "authelia-backend"}, 9091, 9091, ""},
	{"authelia-ldap", workload("os-framework", "app", "authelia-backend"), types.NamespacedName{Namespace: "os-platform", Name: "lldap-service"}, map[string]string{"app": "lldap"}, 3890, 3890, ""},
	// Token cache initialization still uses the LLDAP HTTP API during mesh migration.
	{"authelia-lldap-token", platformAuthelia, types.NamespacedName{Namespace: "os-platform", Name: "lldap-service"}, map[string]string{"app": "lldap"}, 17170, 17170, ""},
	{"entry-gateway-xds", platformWorkload{"os-gateway", gatewayDataPlanePods("app-gateway")}, types.NamespacedName{Namespace: "os-gateway", Name: "envoy-gateway"}, envoyControllerPods, 18000, 18000, ""},
	{"internal-gateway-xds", platformWorkload{"os-gateway", gatewayDataPlanePods("app-access-internal")}, types.NamespacedName{Namespace: "os-gateway", Name: "envoy-gateway"}, envoyControllerPods, 18000, 18000, ""},
	{"app-service-entry-readiness", entryProbeCaller, types.NamespacedName{Namespace: "os-gateway", Name: "app-gateway-l4-mtls"}, gatewayDataPlanePods("app-gateway"), 8443, 8443, ""},
	{"app-service-authz-readiness", entryProbeCaller, types.NamespacedName{Namespace: "os-gateway", Name: "app-gateway-l4-mtls"}, gatewayDataPlanePods("app-gateway"), 9444, 9444, ""},
	{"l4-entry", platformWorkload{"os-network", map[string]string{"app": "l4-bfl-proxy", "tier": "bfl"}}, types.NamespacedName{Namespace: "os-gateway", Name: "app-gateway-l4-mtls"}, gatewayDataPlanePods("app-gateway"), 8443, 8443, ""},
	{"l4-authz", platformWorkload{"os-network", map[string]string{"app": "l4-bfl-proxy", "tier": "bfl"}}, types.NamespacedName{Namespace: "os-gateway", Name: "app-gateway-l4-mtls"}, gatewayDataPlanePods("app-gateway"), 9444, 9444, ""},
}...)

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

// These system-server dependencies still use native transport.
var systemServerNativeFlows = []platformServiceFlow{
	{service: types.NamespacedName{Namespace: "os-platform", Name: "nats"}, to: natsPods, servicePort: 4222, targetPort: 4222, targetName: "nats"},
	{service: types.NamespacedName{Namespace: "os-platform", Name: "redis-cluster-proxy"}, to: kvrocksPods, servicePort: 6379, targetPort: 6666},
	// The current LLDAP workload is not meshed. Limit token verification to its HTTP API port.
	{service: types.NamespacedName{Namespace: "os-platform", Name: "lldap-service"}, to: map[string]string{"app": "lldap"}, servicePort: 17170, targetPort: 17170},
}

// Vault is already Linkerd-injected and does not use traffic-group enrollment.
var systemServerVaultFlow = platformServiceFlow{
	service:     types.NamespacedName{Namespace: "os-framework", Name: "vault-server"},
	to:          map[string]string{"app": "vault-server"},
	servicePort: 3000,
	targetPort:  3000,
}

var systemServerAutheliaFlow = platformServiceFlow{
	service:     types.NamespacedName{Namespace: "os-framework", Name: "authelia-backend"},
	to:          map[string]string{"app": "authelia-backend"},
	servicePort: 9091,
	targetPort:  9091,
}

var systemServerFilesFlow = platformServiceFlow{
	service:     types.NamespacedName{Namespace: "os-framework", Name: "files-service"},
	to:          map[string]string{"app": "files"},
	servicePort: 80,
	targetPort:  80,
}

var systemServerMarketFlow = platformServiceFlow{
	service:     types.NamespacedName{Namespace: "os-framework", Name: "appstore-svc"},
	to:          map[string]string{"app": "appstore"},
	servicePort: 81,
	targetPort:  8080,
}

var systemServerMonitoringFlow = platformServiceFlow{
	service:     types.NamespacedName{Namespace: "os-framework", Name: "monitoring-server"},
	to:          map[string]string{"app": "monitoring-server"},
	servicePort: 80,
	targetPort:  8000,
}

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

var systemServerMeshedProviderFlows = []platformServiceFlow{
	systemServerMarketFlow,
	systemServerMonitoringFlow,
	{service: types.NamespacedName{Namespace: "os-framework", Name: "search3"}, to: map[string]string{"app": "search3"}, servicePort: 80, targetPort: 8080},
}

var appServiceChartRepository = platformServiceFlow{
	name: "app-service-chart-repository",
	from: platformWorkload{"os-framework", map[string]string{
		"tier": "app-service", "traffic.olares.io/app-service-api-mtls": "required",
		platformMeshControlPlaneLabel: "os-mesh",
	}},
	service:     types.NamespacedName{Namespace: "os-framework", Name: "appstore-service"},
	to:          map[string]string{"app": "appstore"},
	servicePort: 82,
	targetPort:  82,
}

var taprHTTP = platformServiceFlow{
	name:        "tapr-http",
	from:        entryProbeCaller,
	service:     types.NamespacedName{Namespace: "os-platform", Name: "middleware-service"},
	to:          map[string]string{"app": "tapr-middleware", "traffic.olares.io/tapr-http-mesh": "required"},
	servicePort: 80,
	targetPort:  9080,
}

const systemServerBFLFlowName = "systemserver-bfl-apps"

var infisicalVault = platformServiceFlow{
	name:        "infisical-user-events",
	from:        platformWorkload{"os-framework", map[string]string{"app": "tapr-sysevent", platformMeshControlPlaneLabel: "os-mesh"}},
	service:     types.NamespacedName{Namespace: "os-protected", Name: "infisical-service"},
	to:          map[string]string{"app": "infisical"},
	servicePort: 8080,
	targetPort:  8080,
	targetName:  "sidecar",
}

func systemServerBFL(tenant string) platformServiceFlow {
	return platformServiceFlow{
		name:        systemServerBFLFlowName,
		from:        platformWorkload{"user-system-" + tenant, map[string]string{"app": "systemserver", platformMeshControlPlaneLabel: "os-mesh"}},
		service:     types.NamespacedName{Namespace: "user-space-" + tenant, Name: "bfl"},
		to:          bflPods,
		servicePort: 80,
		targetPort:  8080,
	}
}

// These HTTP providers still use native transport. Their absence must not
// prevent the tenant system-server from starting or being isolated.
var systemServerOptionalNativeFlows = []platformServiceFlow{
	// The existing Headscale wrapper authenticates management requests forwarded by system-server.
	{service: types.NamespacedName{Namespace: "os-network", Name: "headscale-server-svc"}, to: map[string]string{"app": "headscale"}, servicePort: 8000, targetPort: 8000, targetName: "management"},
}

// Backup rolls independently of its callers. Keep the verified service path
// during enrollment and scope the proxy port to meshed Pods.
var systemServerEnrollingFlows = []platformServiceFlow{
	{service: BackupBackendService, to: map[string]string{"tier": "backup"}, servicePort: 8082, targetPort: 8082},
}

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
	filesIntegrationFlowName          = "files-integration"
	integrationInfisicalFlowName      = "integration-infisical"
)

// IsTenantFSNotifyService identifies the Service shipped with the optional tenant FSNotify chart.
func IsTenantFSNotifyService(key types.NamespacedName) bool {
	return IsUserSystemNamespaces(key.Namespace) && key.Name == "fsnotify-svc"
}

func tenantFSNotifyKvrocksFlow(namespace string) platformServiceFlow {
	return platformServiceFlow{"tenant-fsnotify-kvrocks", workload(namespace, "app", "jfsnotify-proxy"), KvrocksBackendService, kvrocksPods, 6379, 6666, ""}
}

func autheliaBFLFlow(space string) platformServiceFlow {
	return platformServiceFlow{autheliaBFLFlowName, platformAuthelia, types.NamespacedName{Namespace: space, Name: "bfl"}, bflPods, 80, 8080, ""}
}

func autheliaBFLMeshFlow(space string) platformServiceFlow {
	flow := autheliaBFLFlow(space)
	flow.name += "-mesh"
	flow.from.selector = maps.Clone(flow.from.selector)
	flow.from.selector[platformMeshControlPlaneLabel] = "os-mesh"
	return flow
}

func vaultBFLFlow(space string) platformServiceFlow {
	return platformServiceFlow{"vault-bfl", platformVault, types.NamespacedName{Namespace: space, Name: "bfl"}, bflPods, 80, 8080, ""}
}

func platformTrafficFlows(namespace string) []platformServiceFlow {
	var tenant string
	for _, prefix := range []string{"user-space-", "user-system-"} {
		if suffix, ok := strings.CutPrefix(namespace, prefix); ok && suffix != "" {
			tenant = suffix
			break
		}
	}
	if tenant == "" {
		return platformServiceFlows
	}
	space, system := "user-space-"+tenant, "user-system-"+tenant
	frontend := func(app string) platformWorkload {
		return platformWorkload{space, map[string]string{"app": app, platformMeshControlPlaneLabel: "os-mesh"}}
	}
	auth := types.NamespacedName{Namespace: system, Name: "authelia-backend"}
	bfl := types.NamespacedName{Namespace: space, Name: "bfl"}
	systemProxy := map[string]string{"app": "systemserver"}
	bflCaller := platformWorkload{space, map[string]string{"tier": "bfl", platformMeshControlPlaneLabel: "os-mesh"}}
	return []platformServiceFlow{
		{"authelia-frontend-auth", frontend("authelia"), auth, systemProxy, 9091, 9091, "auth-proxy"},
		{"desktop-auth", frontend("olares-app"), auth, systemProxy, 9091, 9091, "auth-proxy"},
		{"wizard-auth", frontend("wizard"), auth, systemProxy, 9091, 9091, "auth-proxy"},
		{"wizard-vault", frontend("wizard"), types.NamespacedName{Namespace: system, Name: "vault-server"}, systemProxy, 3000, 3000, ""},
		{"desktop-vault", frontend("olares-app"), types.NamespacedName{Namespace: system, Name: "vault-server"}, systemProxy, 3000, 3000, ""},
		{"desktop-logout", frontend("olares-app"), types.NamespacedName{Namespace: space, Name: "authelia-svc"}, map[string]string{"app": "authelia"}, 80, 80, ""},
		{"login-bfl", frontend("authelia"), bfl, bflPods, 80, 8080, ""},
		{"desktop-bfl", frontend("olares-app"), bfl, bflPods, 80, 8080, ""},
		{"wizard-bfl", frontend("wizard"), bfl, bflPods, 80, 8080, ""},
		systemServerBFL(tenant),
		{"tapr-images-bfl", platformWorkload{system, map[string]string{
			"app": "tapr-images", platformMeshControlPlaneLabel: "os-mesh",
		}}, bfl, bflPods, 80, 8080, ""},
		// Password reset must remain reachable independently of the app-service proxy Service.
		{"bfl-auth-reset", bflCaller, types.NamespacedName{Namespace: system, Name: "authelia-backend-provider"}, systemProxy, 28080, 28080, ""},
		{"bfl-app-service", bflCaller, types.NamespacedName{Namespace: system, Name: "app-service"}, systemProxy, 28080, 28080, ""},
		{"bfl-backup-mesh", platformWorkload{space, map[string]string{
			"tier": "bfl", platformMeshControlPlaneLabel: "os-mesh",
		}}, BackupBackendService, map[string]string{"tier": "backup"}, 8082, 8082, ""},
		{"desktop-app-service", frontend("olares-app"), types.NamespacedName{Namespace: system, Name: "app-service"}, systemProxy, 28080, 28080, ""},
		{"desktop-secrets", frontend("olares-app"), types.NamespacedName{Namespace: system, Name: "secret"}, systemProxy, 28080, 28080, ""},
		{"desktop-citus", frontend("olares-app"), CitusBackendService, citusPods, 5432, 5432, ""},
		{"desktop-nats", frontend("olares-app"), NATSBackendService, natsPods, 4222, 4222, "nats"},
		{"desktop-redis", frontend("olares-app"), KvrocksBackendService, kvrocksPods, 6379, 6666, ""},
		tenantFSNotifyKvrocksFlow(system),
		{"bfl-cert-refresh", platformWorkload{space, map[string]string{
			"app.kubernetes.io/name": "bfl-cert-refresh", platformMeshControlPlaneLabel: "os-mesh",
		}}, bfl, bflPods, 80, 8080, ""},
		autheliaBFLFlow(space),
		autheliaBFLMeshFlow(space),
		vaultBFLFlow(space),
	}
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
	flows := platformTrafficFlows(namespace)
	if !IsUserSpaceNamespaces(namespace) {
		return flows
	}
	result := make([]platformServiceFlow, 0, len(flows))
	for _, f := range flows {
		switch f.name {
		case "authelia-frontend-auth", "desktop-auth", "wizard-auth", "bfl-auth-reset":
			f.service = types.NamespacedName{Namespace: "os-framework", Name: "authelia-backend"}
			f.to = map[string]string{"app": "authelia-backend"}
			f.servicePort, f.targetPort, f.targetName = 9091, 9091, "authelia"
		case "wizard-vault", "desktop-vault":
			f.service = types.NamespacedName{Namespace: "os-framework", Name: "vault-server"}
			f.to = map[string]string{"app": "vault-server"}
			f.servicePort, f.targetPort, f.targetName = 3000, 3000, "server"
		case "bfl-app-service", "desktop-app-service":
			f.service = types.NamespacedName{Namespace: "os-framework", Name: "app-service"}
			f.to = map[string]string{"tier": "app-service"}
			f.servicePort, f.targetPort, f.targetName = 6755, 6755, "api"
		case "desktop-secrets":
			continue // No receiver-side grant for the legacy secret proxy.
		default:
			result = append(result, f)
			continue
		}
		f.name = "direct-" + f.name
		result = append(result, f)
	}
	return result
}

func (flow platformServiceFlow) destination() (map[string]string, []netv1.NetworkPolicyPort) {
	ports := []netv1.NetworkPolicyPort{tcpPort(flow.targetPort)}
	if flow.name == "desktop-citus" {
		return citusCoordinatorPods(), ports
	}
	if flow.name == "desktop-nats" || flow.name == "desktop-redis" {
		return flow.to, ports
	}
	if flow.from.selector[platformMeshControlPlaneLabel] == "" || flow.name == filesFSNotifyFlowName ||
		flow.name == monitoringKubeSphereFlowName || flow.name == appServiceKubeSphereFlowName || flow.name == appServicePrometheusFlowName {
		return flow.to, ports
	}
	selector := maps.Clone(flow.to)
	selector[platformMeshControlPlaneLabel] = flow.from.selector[platformMeshControlPlaneLabel]
	if strings.HasPrefix(flow.name, "direct-") {
		return selector, []netv1.NetworkPolicyPort{tcpPort(4143)}
	}
	switch flow.name {
	case systemServerBFLFlowName:
		selector["traffic.olares.io/bfl-api-mtls"] = "required"
		return selector, []netv1.NetworkPolicyPort{tcpPort(4143)}
	case filesIntegrationFlowName, integrationInfisicalFlowName:
		selector["traffic.olares.io/platform-mesh"] = "true"
		return selector, []netv1.NetworkPolicyPort{tcpPort(4143)}
	case taprHTTP.name, infisicalVault.name:
		return selector, []netv1.NetworkPolicyPort{tcpPort(4143)}
	}
	return selector, append(ports, tcpPort(4143))
}

func (flow platformServiceFlow) destinationSelector(labels map[string]string) metav1.LabelSelector {
	selector := metav1.LabelSelector{MatchLabels: labels}
	switch flow.name {
	case filesFSNotifyFlowName:
		// The optional JuiceFS multicast proxy uses framed TCP on its native listener.
		selector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: platformMeshControlPlaneLabel, Operator: metav1.LabelSelectorOpDoesNotExist}}
	case monitoringKubeSphereFlowName, appServiceKubeSphereFlowName, kubeSpherePrometheusFlowName,
		appServicePrometheusFlowName, prometheusKubeStateMainFlowName, prometheusKubeStateSelfFlowName:
		selector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: platformMeshControlPlaneLabel, Operator: metav1.LabelSelectorOpDoesNotExist}}
	}
	return selector
}

func PlatformTrafficServices(namespace string) []types.NamespacedName {
	var keys []types.NamespacedName
	if namespace == appServiceChartRepository.from.namespace {
		keys = append(keys, appServiceChartRepository.service, taprHTTP.service, infisicalVault.service, systemServerVaultFlow.service, systemServerFilesFlow.service, systemServerMarketFlow.service, systemServerMonitoringFlow.service)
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
	for _, flow := range append(flows, infisicalVault) {
		// Backup and JuiceFS notifications are optional. Their egress grants
		// still reconcile when their verified Services appear.
		if flow.service == BackupBackendService || flow.name == filesFSNotifyFlowName {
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
		keys = append(keys, types.NamespacedName{Namespace: "os-platform", Name: "citus-headless"}, infisicalVault.service)
		for _, flow := range systemServerNativeFlows {
			keys = append(keys, flow.service)
		}
	}
	return keys
}

func PlatformTrafficNamespaces(service types.NamespacedName) []string {
	if IsTenantFSNotifyService(service) {
		return []string{KvrocksBackendService.Namespace}
	}
	if service == appServiceChartRepository.service {
		return []string{appServiceChartRepository.from.namespace}
	}
	if service == taprHTTP.service {
		return []string{taprHTTP.from.namespace}
	}
	if service == infisicalVault.service {
		return []string{infisicalVault.from.namespace}
	}
	if service == systemServerVaultFlow.service || service == systemServerFilesFlow.service ||
		service == systemServerMarketFlow.service || service == systemServerMonitoringFlow.service {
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
	if includeEgress && namespace == appServiceChartRepository.from.namespace {
		// The Market Helm chart owns ingress so this optional dependency
		// doesn't isolate Market before its strict rollout.
		policies = append(policies, appServiceChartRepository.egressPolicy(services[appServiceChartRepository.service]))
		policies = append(policies, taprHTTP.egressPolicy(services[taprHTTP.service]))
		policies = append(policies, infisicalVault.egressPolicy(services[infisicalVault.service]))
	}
	if namespace == platformAuthelia.namespace {
		autheliaPods := maps.Clone(platformAuthelia.selector)
		autheliaPods[platformMeshControlPlaneLabel] = MeshControlPlaneNamespace
		policies = append(policies,
			tenantSystemServerMeshIngress(systemServerAutheliaIngressName, systemServerAutheliaFlow, services[systemServerAutheliaFlow.service], metav1.LabelSelector{
				MatchLabels: autheliaPods, MatchExpressions: []metav1.LabelSelectorRequirement{excludeStrictAuthBackend},
			}),
			tenantSystemServerMeshIngress(systemServerVaultIngressName, systemServerVaultFlow, services[systemServerVaultFlow.service], metav1.LabelSelector{
				MatchLabels: maps.Clone(platformVault.selector),
			}),
			tenantSystemServerMeshIngress(systemServerFilesIngressName, systemServerFilesFlow, services[systemServerFilesFlow.service], metav1.LabelSelector{
				MatchLabels: maps.Clone(platformFiles.selector),
			}),
			tenantSystemServerMeshIngress(systemServerMarketIngressName, systemServerMarketFlow, services[systemServerMarketFlow.service], metav1.LabelSelector{
				MatchLabels:      map[string]string{"app": "appstore", platformMeshControlPlaneLabel: MeshControlPlaneNamespace, "traffic.olares.io/platform-mesh": "true"},
				MatchExpressions: []metav1.LabelSelectorRequirement{excludeStrictMarket},
			}),
			tenantSystemServerMeshIngress(systemServerMonitoringIngressName, systemServerMonitoringFlow, services[systemServerMonitoringFlow.service], metav1.LabelSelector{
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

// SystemServerDependencyServices lists the Services read when generating route egress.
func SystemServerDependencyServices() []types.NamespacedName {
	keys := make([]types.NamespacedName, 0, 3+len(systemServerNativeFlows)+len(systemServerMeshedProviderFlows)+len(systemServerOptionalNativeFlows)+len(systemServerEnrollingFlows))
	keys = append(keys, systemServerVaultFlow.service, taprHTTP.service, systemServerFilesFlow.service)
	for _, flow := range systemServerNativeFlows {
		keys = append(keys, flow.service)
	}
	for _, flow := range systemServerMeshedProviderFlows {
		keys = append(keys, flow.service)
	}
	for _, flow := range systemServerOptionalNativeFlows {
		keys = append(keys, flow.service)
	}
	for _, flow := range systemServerEnrollingFlows {
		keys = append(keys, flow.service)
	}
	return keys
}

// SystemServerDependencyEgressRules scopes the verified native dependencies and
// the enrolled endpoints used by the system-server provider proxy.
func SystemServerDependencyEgressRules(services map[types.NamespacedName]*corev1.Service) []netv1.NetworkPolicyEgressRule {
	rules := taprHTTP.egressRules(services[taprHTTP.service])
	for _, flow := range systemServerNativeFlows {
		rules = append(rules, flow.egressRules(services[flow.service])...)
	}
	for _, flow := range systemServerMeshedProviderFlows {
		if !flow.matchesService(services[flow.service]) {
			continue
		}
		// The VIP can select unenrolled Pods during a rollout. Allow
		// only Linkerd-discovered endpoints of the enrolled workload.
		destination := maps.Clone(flow.to)
		destination[platformMeshControlPlaneLabel] = "os-mesh"
		destination["traffic.olares.io/platform-mesh"] = "true"
		ports := []netv1.NetworkPolicyPort{tcpPort(4143)}
		if flow.service != systemServerMarketFlow.service && flow.service != systemServerMonitoringFlow.service {
			ports = append([]netv1.NetworkPolicyPort{tcpPort(flow.targetPort)}, ports...)
		}
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To:    []netv1.NetworkPolicyPeer{platformPeer(flow.service.Namespace, destination)},
			Ports: ports,
		})
	}
	// The Wizard uses Vault's public RPC listener through the tenant proxy.
	// Admit meshed Vault endpoints only; the Service also exposes admin RPC.
	if systemServerVaultFlow.matchesService(services[systemServerVaultFlow.service]) {
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To:    []netv1.NetworkPolicyPeer{platformPeer(platformVault.namespace, maps.Clone(platformVault.selector))},
			Ports: []netv1.NetworkPolicyPort{tcpPort(systemServerVaultFlow.targetPort), tcpPort(4143)},
		})
	}
	if systemServerFilesFlow.matchesService(services[systemServerFilesFlow.service]) {
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To:    []netv1.NetworkPolicyPeer{platformPeer(platformFiles.namespace, maps.Clone(platformFiles.selector))},
			Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
		})
	}
	for _, flow := range systemServerOptionalNativeFlows {
		rules = append(rules, flow.egressRules(services[flow.service])...)
	}
	for _, flow := range systemServerEnrollingFlows {
		service := services[flow.service]
		if !flow.matchesService(service) {
			continue
		}
		rules = append(rules, flow.egressRules(service)...)
		destination := maps.Clone(flow.to)
		destination[platformMeshControlPlaneLabel] = "os-mesh"
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To:    []netv1.NetworkPolicyPeer{platformPeer(flow.service.Namespace, destination)},
			Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
		})
	}
	return rules
}

// SystemServerProviderEgressRules scopes the verified provider proxy destinations.
func SystemServerProviderEgressRules(tenant string, infisical, bfl, appService *corev1.Service) []netv1.NetworkPolicyEgressRule {
	if tenant == "" {
		return nil
	}
	// The tenant and event clients both reach the vault through Linkerd.
	rules := infisicalVault.egressRules(infisical)
	rules = append(rules, systemServerBFL(tenant).egressRules(bfl)...)
	appServiceFlow := platformServiceFlow{
		service:     types.NamespacedName{Namespace: "os-framework", Name: "app-service"},
		to:          map[string]string{"tier": "app-service"},
		servicePort: 6755,
		targetPort:  6755,
	}
	if appServiceFlow.matchesService(appService) {
		// Do not grant the VIP, which may still serve unenrolled endpoints.
		target := map[string]string{
			"tier": "app-service", platformMeshControlPlaneLabel: "os-mesh",
			"traffic.olares.io/app-service-api-mtls": "required",
		}
		rules = append(rules, netv1.NetworkPolicyEgressRule{
			To:    []netv1.NetworkPolicyPeer{platformPeer(appServiceFlow.service.Namespace, target)},
			Ports: []netv1.NetworkPolicyPort{tcpPort(4143)},
		})
	}
	return rules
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
	destination, ports := flow.destination()
	peer := platformPeer(flow.service.Namespace, destination)
	selector := flow.destinationSelector(destination)
	peer.PodSelector = &selector
	rules := []netv1.NetworkPolicyEgressRule{{
		To:    []netv1.NetworkPolicyPeer{peer},
		Ports: ports,
	}}
	switch flow.name {
	case infisicalVault.name, systemServerBFLFlowName, filesFSNotifyFlowName, filesIntegrationFlowName, integrationInfisicalFlowName:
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
	switch flow.name {
	case filesFSNotifyFlowName, filesIntegrationFlowName, integrationInfisicalFlowName:
		if exactIPCIDR(service.Spec.ClusterIP) == "" {
			return false
		}
	}
	for _, port := range service.Spec.Ports {
		if port.Port != flow.servicePort || port.Protocol != corev1.ProtocolTCP {
			continue
		}
		if flow.name == filesFSNotifyFlowName && port.AppProtocol != nil {
			continue
		}
		if (flow.name == filesIntegrationFlowName || flow.name == integrationInfisicalFlowName) &&
			(port.AppProtocol == nil || *port.AppProtocol != "http") {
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
	if len(policy.Spec.Ingress) == 0 {
		return
	}
	// Native protocols and the independent Entry mTLS and xDS channels.
	switch policy.Name {
	case "olares-platform-authelia-lldap-token-ingress", "olares-platform-notifications-directory-ingress", lldapExistingCallersIngress, HeadscaleHostIngressName:
		// These existing direct paths remain independent of mesh enrollment.
		return
	case "olares-platform-" + monitoringKubeSphereFlowName + "-ingress", "olares-platform-" + appServiceKubeSphereFlowName + "-ingress",
		"olares-platform-" + kubeSpherePrometheusFlowName + "-ingress", "olares-platform-" + appServicePrometheusFlowName + "-ingress",
		"olares-platform-" + prometheusKubeStateMainFlowName + "-ingress", "olares-platform-" + prometheusKubeStateSelfFlowName + "-ingress":
		// These bootstrap-installed monitoring workloads have no mesh listener.
		return
	case "olares-platform-app-service-nats-ingress", "olares-platform-backup-nats-ingress",
		"olares-platform-authelia-nats-ingress", "olares-platform-lldap-nats-ingress", "olares-platform-vault-nats-ingress",
		"olares-platform-desktop-nats-ingress", "olares-platform-desktop-redis-ingress", "olares-platform-authelia-ldap-ingress",
		"olares-platform-lldap-citus-ingress", "olares-platform-authelia-citus-ingress", "olares-platform-infisical-citus-ingress", "olares-platform-vault-citus-ingress",
		"olares-platform-infisical-kvrocks-ingress", "olares-platform-files-kvrocks-ingress",
		"olares-platform-fsnotify-kvrocks-ingress", "olares-platform-fsnotify-daemon-kvrocks-ingress",
		"olares-platform-files-fsnotify-ingress",
		tenantFSNotifyKvrocksIngressName,
		"olares-platform-entry-gateway-xds-ingress", "olares-platform-internal-gateway-xds-ingress",
		"olares-platform-l4-entry-ingress", "olares-platform-l4-authz-ingress", l4HostIngressName,
		"olares-platform-app-service-entry-readiness-ingress", "olares-platform-app-service-authz-readiness-ingress":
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
