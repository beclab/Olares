package constants

import (
	"flag"
	"os"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/sets"
)

const (
	KubeSphereAPIScheme                = "http"
	ApplicationDefaultThirdLevelDomain = "applications.app.bytetrade.io/default-thirdlevel-domains"
	ApplicationGPUInjectAnnotation     = "applications.app.bytetrade.io/gpu-inject"
	ApplicationNameLabel               = "applications.app.bytetrade.io/name"
	ApplicationMacvlanInitLabel        = "applications.app.bytetrade.io/macvlan-init"
	MacvlanReplyInitContainerName      = "macvlan-reply-via-eth0"
	OverlayMacvlanNetworkName          = "underlay-macvlan"
	OverlayMacvlanNetworkNamespace     = "kube-system"
	ApplicationRawAppNameLabel         = "applications.app.bytetrade.io/raw-app-name"
	ApplicationAppGroupLabel           = "applications.app.bytetrade.io/group"
	ApplicationAuthorLabel             = "applications.app.bytetrade.io/author"
	ApplicationOwnerLabel              = "applications.app.bytetrade.io/owner"
	ApplicationMiddlewareLabel         = "applications.app.bytetrade.io/middleware"
	ApplicationIconLabel               = "applications.app.bytetrade.io/icon"
	ApplicationEntrancesKey            = "applications.app.bytetrade.io/entrances"
	// EntranceTypeDev marks a development-only entrance (e.g. direct pod-IP
	// access created by background processes). Dev entrances are excluded from
	// entrance-status tracking since they have no backing Service to resolve.
	EntranceTypeDev               = "dev"
	ApplicationPortsKey           = "applications.app.bytetrade.io/ports"
	ApplicationSystemServiceLabel = "applications.app.bytetrade.io/system_service"
	ApplicationTitleLabel         = "applications.app.bytetrade.io/title"
	ApplicationImageLabel         = "applications.app.bytetrade.io/images"
	ApplicationTargetLabel        = "applications.app.bytetrade.io/target"
	ApplicationRunAsUserLabel     = "applications.apps.bytetrade.io/runasuser"
	// UserspacePrepareInitContainerName is the platform-injected init
	// container that brings userspace hostPath directories to 1000:1000.
	UserspacePrepareInitContainerName = "olares-prepare-userspace"
	// UserspaceUID / UserspaceGID are the ownership and access identity
	// Olares fixes for everything under a user's space. Both the
	// directories on disk and the app processes converge on this pair.
	UserspaceUID                int64 = 1000
	UserspaceGID                int64 = 1000
	ApplicationVersionLabel           = "applications.app.bytetrade.io/version"
	ApplicationSourceLabel            = "applications.app.bytetrade.io/source"
	ApplicationTailScaleKey           = "applications.app.bytetrade.io/tailscale"
	ApplicationRequiredGPU            = "applications.app.bytetrade.io/required_gpu"
	AppPodGPUConsumePolicy            = "gpu.bytetrade.io/app-pod-consume-policy"
	AppGPUConsumerLabel               = "gpu.bytetrade.io/consumer"
	ApplicationPolicies               = "applications.app.bytetrade.io/policies"
	ApplicationMobileSupported        = "applications.app.bytetrade.io/mobile_supported"
	ApplicationClusterDep             = "applications.app.bytetrade.io/need_cluster_scoped_app"
	ApplicationGroupClusterDep        = "applications.app.bytetrade.io/need_cluster_scoped_group"
	UserContextAttribute              = "username"
	KubeSphereClientAttribute         = "ksclient"
	MarketSource                      = "X-Market-Source"
	MarketUser                        = "X-Market-User"
	StudioSource                      = "devbox"
	ApplicationInstallUserLabel       = "applications.app.bytetrade.io/install_user"
	BflUserKey                        = "X-Bfl-User"
	// OperationRequestIDHeader lets a caller choose the durable request ID of
	// the operation it sends (a UUID); see stampDurableOperationRequest.
	OperationRequestIDHeader = "X-Operation-Request-Id"

	InstanceIDLabel         = "workflows.argoproj.io/controller-instanceid"
	WorkflowOwnerLabel      = "workflows.app.bytetrade.io/owner"
	WorkflowNameLabel       = "workflows.app.bytetrade.io/name"
	WorkflowTitleAnnotation = "workflows.app.bytetrade.io/title"

	OwnerNamespacePrefix = "user-space"
	OwnerNamespaceTempl  = "%s-%s"
	UserSpaceDirPVC      = "userspace-dir"

	UserAppDataDirPVC = "appcache-dir"

	UserChartsPath = "./userapps"

	EnvoyUID int64 = 1555
	// LinkerdProxyUID is the upstream linkerd-proxy default runAsUser.
	LinkerdProxyUID int64 = 2102
	// Linkerd admin / inbound / tap ports (align with linkerd-init inbound-ports-to-ignore).
	LinkerdTapPort     = 4190
	LinkerdAdminPort   = 4191
	LinkerdInboundPort = 4143
	// Mesh agent UIDs (16xx band; orthogonal to Envoy 1555 / d2 1556 / linkerd 2102 / nginx:alpine 101).
	MeshInAgentUID  int64 = 1651
	MeshOutAgentUID int64 = 1652
	// MeshAgentUIDReservedStart marks 1653+ for future mesh-* sidecars (do not reuse for apps).
	MeshAgentUIDReservedStart int64 = 1653

	// Mesh-in CT-1 control-plane object names (WI-OC-MESH-IN-CT1-02).
	MeshInSharedHostsCMName         = "olares-mesh-in-shared-hosts"
	MeshInSharedHostsFileName       = "shared-hosts.txt"
	MeshInTLSHostsFileName          = "tls-hosts.txt"
	MeshInSharedHostsManagedByLabel = "gateway.olares.io/mesh-in-shared-hosts-managed-by"
	MeshInTLSSecretNamePrefix       = "olares-mesh-in-tls-"
	MeshInCertsVolumeName           = "olares-mesh-in-certs"
	MeshInAgentContainerName        = "olares-mesh-in-agent"
	MeshInCertCacheMax              = 16
	MeshInCertCacheInactive         = "10m"
	MeshInCertCacheValid            = "1m"
	MeshInProxyReadTimeout          = "600s"
	MeshInProxySendTimeout          = "600s"
	// MeshInMaxBodySize lifts nginx's built-in 1m request-body cap for Shared
	// east-west relays (e.g. audio embeddings). 100m covers typical API uploads
	// while still bounding abuse at this hop; destination apps may set a lower
	// limit. With proxy_request_buffering off, this does not require buffering
	// the full body in the 64Mi sidecar.
	MeshInMaxBodySize               = "100m"
	LabelTLSReplica                 = "gateway.olares.io/tls-replica"
	DefaultEnvoyLogLevel            = "debug"
	EnvoyImageVersion               = "beclab/envoy:v1.25.11.1"
	EnvoyContainerName              = "olares-envoy-sidecar"
	EnvoyAdminPort                  = 15000
	EnvoyAdminPortName              = "proxy-admin"
	EnvoyInboundListenerPort        = 15003
	EnvoyInboundListenerPortName    = "proxy-inbound"
	EnvoyOutboundListenerPort       = 15001
	EnvoyOutboundListenerPortName   = "proxy-outbound"
	EnvoyLivenessProbePort          = 15008
	EnvoyConfigFileName             = "envoy.yaml"
	EnvoyConfigFilePath             = "/config"
	EnvoyConfigOnlyOutBoundFileName = "envoy2.yaml"
	WsContainerName                 = "olares-ws-sidecar"
	WsContainerImage                = "WS_CONTAINER_IMAGE"

	UploadContainerName  = "olares-upload-sidecar"
	UploadContainerImage = "UPLOAD_CONTAINER_IMAGE"

	SidecarConfigMapVolumeName = "olares-sidecar-config"
	SidecarInitContainerName   = "olares-sidecar-init"
	EnvoyConfigWorkDirName     = "envoy-config"

	ByteTradeAuthor = "bytetrade.io"
	PatchOpAdd      = "add"
	PatchOpReplace  = "replace"
	PatchOpRemove   = "remove"
	EnvGPUType      = "GPU_TYPE"

	// gpu resource keys
	NvidiaGPU    = "nvidia.com/gpu"
	NvidiaGPUMem = "nvidia.com/gpumem"
	//	NvidiaGB10GPU = "nvidia.com/gb10"
	AMDAPU    = "amd.com/apu"
	AMDGPU    = "amd.com/gpu"
	IntelIGPU = "gpu.intel.com/i915"
	IntelGPU  = "gpu.intel.com/xe"
	// IntelVGPU / IntelVGPUMem are the HAMi-scheduled resources the Intel GPU
	// plugin advertises for discrete cards from 1.12.8 on; IntelGPU is then
	// only a legacy key the webhook strips.
	IntelVGPU    = "intel.com/vgpu"
	IntelVGPUMem = "intel.com/vgpumem"

	// PodRequiredGPUMemory / PodLimitedGPUMemory are pod-template annotations a
	// chart uses to declare its GPU-memory quota for the auto-resource ("-1")
	// sentinel. They exist because only nvidia can carry that quota as a
	// container resource: nvidia.com/gpumem is exempted from the scheduler's
	// capacity check by HAMi's extender (managedResources.ignoredByScheduler),
	// and no such exemption exists for the discrete AMD/Intel cards, whose
	// device plugins advertise a card count and nothing else. A chart that put
	// amd.com/gpumem in resources would leave the pod Pending on
	// "Insufficient amd.com/gpumem" forever, and reusing nvidia.com/gpumem is
	// no better: the gpu-limit webhook strips it from limits for a non-nvidia
	// mode but never touches requests, and the apiserver then rejects the pod
	// with "Limit must be set for non overcommitable resources".
	//
	// An annotation is inert to the scheduler, so it carries the number without
	// any of that. The value is a plain Kubernetes quantity ("23Gi"), read the
	// same way as the manifest's requiredGPUMemory it backfills — unlike
	// nvidia.com/gpumem, which HAMi defines as a bare MiB count.
	PodRequiredGPUMemory = "gpu.bytetrade.io/required-gpu-memory"
	PodLimitedGPUMemory  = "gpu.bytetrade.io/limited-gpu-memory"

	// NodeIntelRegisterKey is the node annotation written by the Intel GPU
	// device plugin. Its value lists each Intel card as
	// "<igpu|dgpu>,<cardN>,<i915|xe>,<name>,<architecture>,<codename>,<mem>"
	// entries joined by ':' (mem is discrete VRAM bytes, 0 for integrated). It
	// lets the gpu-limit webhook pick gpu.intel.com/i915 vs gpu.intel.com/xe
	// from the real bound driver instead of guessing from integrated/discrete.
	NodeIntelRegisterKey = "bytetrade.io/node-intel-register"
	// NodeAmdRegisterKey is the node annotation written by the AMD GPU device
	// plugin. The value uses the same tuple format as NodeIntelRegisterKey,
	// with driver amdgpu (e.g. "dgpu,card1,amdgpu,<name>,<arch>,<codename>,<mem>").
	NodeAmdRegisterKey = "bytetrade.io/node-amd-register"

	AuthorizationLevelOfPublic   = "public"
	AuthorizationLevelOfPrivate  = "private"
	AuthorizationLevelOfInternal = "internal"

	DependencyTypeSystem = "system"
	DependencyTypeApp    = "application"
	AppDataDirURL        = "http://files-service.os-framework/api/resources/drive/Data/"

	// AppCacheDeleteURL is the Files endpoint that deletes app cache dirs on
	// every node in one call, on Files' internal port.
	AppCacheDeleteURL = "http://files-service.os-framework:8081/api/internal/app-cache/delete"
	// NoderouteTokenPath is the projected SA token (audience
	// noderoute/os-framework/files-service) sent to Files; kubelet rotates it.
	NoderouteTokenPath   = "/var/run/secrets/noderoute/token"
	NoderouteTokenHeader = "X-Noderoute-Token"

	UserSpaceDirKey   = "userspace_hostpath"
	UserAppDataDirKey = "appcache_hostpath"

	OIDCSecret = "oidc-secret"

	AppMarketSourceKey = "bytetrade.io/market-source"
	// OfficialMarketSource is the source ID Market assigns to the official index.
	OfficialMarketSource = "market.olares"

	// AppChartOwnerKey records the user who uploaded the chart the app was
	// installed from. It is only meaningful for uploaded (non-market) apps;
	// market apps leave it empty and fall back to the installing user. Stamped
	// at install time and read when building push events (chartOwner field).
	AppChartOwnerKey = "app.bytetrade.io/chart-owner"

	// EnvRefStatus* constants for AppEnvVar.ValueFrom.Status (used for both SystemEnv and UserEnv references)
	EnvRefStatusPending  = "pending"
	EnvRefStatusSynced   = "synced"
	EnvRefStatusNotFound = "notfound"

	OlaresEnvHelmValuesKey = "olaresEnv"
	SystemEnvHelmValuesKey = "system"
	AppEnvHelmValuesKey    = "app"

	// AppEnvSyncAnnotation triggers AppEnvController to sync environment values from SystemEnv or UserEnv changes
	AppEnvSyncAnnotation = "appenv.bytetrade.io/sync-triggered-by"

	AppForceUninstall         = "ForceUninstall"
	AppForceUninstalled       = "ForceUninstalled"
	AppUnschedulable          = "Unschedulable"
	AppHamiSchedulable        = "HamiUnschedulable"
	AppStopByUser             = "StopByUser"
	AppStopDueToInitFailed    = "InitFailed"
	AppStopDueToStartUpFailed = "StartUpFailed"
	AppStopDueToEvicted       = "Evicted"

	AppSharedEntrancesLabel = "app.bytetrade.io/shared-entrance"
	AppMiddlewareLabel      = "app.bytetrade.io/middleware"

	// AppApiVersionLabel marks an Application / ApplicationManager / namespace
	// / workload with the OlaresManifest schema version (currently only v3 is
	// stamped). This is a SCHEMA marker — a v3 app may be either a shared
	// cluster-wide singleton or a regular per-user app, depending on
	// options.shared in the manifest. Use AppSharedLabel to discriminate
	// between those two; api-version=v3 alone does NOT imply shared.
	AppApiVersionLabel = "app.bytetrade.io/api-version"
	AppVersionV3       = "v3"

	// AppSharedLabel marks an Application / ApplicationManager / namespace /
	// workload as a shared cluster-wide app. Stamped at install time by the
	// v3 install handler when ApplicationConfig.Shared is true (i.e.
	// apiVersion: v3 + options.shared: true) and propagated by the
	// Application controller. Drives admin-only lifecycle, cluster-wide
	// visibility, NATS fan-out, NetworkPolicy fast-path, etc. Per-user v3
	// apps do NOT carry this label and are handled like v1 apps.
	AppSharedLabel        = "app.bytetrade.io/app-shared"
	AppSharedTrue         = "true"
	AppClonedFromKey      = "app.bytetrade.io/app-cloned-from"
	AppClonedFromTemplate = "template"
	AppClonedFromApp      = "app"

	OneContainerMultiDeviceSplitSymbol = ":"
	ArchLabelKey                       = "kubernetes.io/arch"
	CudaVersionLabelKey                = "gpu.bytetrade.io/cuda"
	NodeNvidiaRegistryKey              = "hami.io/node-nvidia-register"
	// NodeHandshakeKey is the liveness half of the pair HAMi's device plugin
	// patches onto a node alongside NodeNvidiaRegistryKey. The register
	// annotation is never cleared once written, so the handshake is the only
	// thing that says whether the cards it lists are still there.
	NodeHandshakeKey = "hami.io/node-handshake"
	// NodeIntelHAMIRegisterKey / NodeIntelHandshakeKey are the same pair for
	// the Intel discrete cards the Intel GPU plugin publishes in HAMi mode.
	NodeIntelHAMIRegisterKey = "hami.io/node-intel-register"
	NodeIntelHandshakeKey    = "hami.io/node-handshake-intel"
	// NodeIntelCardsKey sits next to NodeIntelHAMIRegisterKey and lists, per
	// card ID, the DRM card name, PCI address and the support types the card
	// offers: [{"uuid","card","bdf","supportTypes"}].
	NodeIntelCardsKey = "gpu.bytetrade.io/node-intel-cards"
)

var (
	empty = sets.Empty{}
	// Sources represents the source of the application.
	Sources = sets.String{"market": empty, "custom": empty, "devbox": empty, "system": empty, "unknown": empty}
	// ResourceTypes represents the type of application system supported.
	ResourceTypes = sets.String{"app": empty, "recommend": empty, "model": empty, "agent": empty, "middleware": empty}
)

var (
	// APIServerListenAddress server address for api server.
	APIServerListenAddress = ":6755"
	// WebhookServerListenAddress server address for webhook server.
	WebhookServerListenAddress = ":8433"
	// KubeSphereAPIHost kubesphere api host.
	KubeSphereAPIHost string

	CHART_REPO_URL string = "http://appstore-service.os-framework:82/"

	OLARES_APP_NAME = "olares-app"

	// RemoteOptionsDomainWhitelist restricts which domains the remote-options
	// proxy (proxyRemoteOptions) may fetch from. The proxy lets any normal user
	// have app-service issue an outbound GET, so without a whitelist it becomes
	// an open proxy / SSRF vector to arbitrary URLs. Validating only against the
	// remoteOptions URL declared in the app manifest is insufficient, because a
	// user can bypass that by uploading a custom chart, so we gate on an
	// explicit domain whitelist instead. Currently only the Olares app CDN is
	// used, but it is kept as a list for future entries. Override at runtime
	// with the comma-separated REMOTE_OPTIONS_DOMAIN_WHITELIST env var.
	RemoteOptionsDomainWhitelist = []string{"app.cdn.olares.com"}
)

// IsRemoteOptionsHostAllowed reports whether host is permitted by the
// remote-options domain whitelist. A whitelist entry matches the exact host or
// any of its subdomains (both compared case-insensitively). An empty whitelist
// denies everything.
func IsRemoteOptionsHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return false
	}
	for _, d := range RemoteOptionsDomainWhitelist {
		d = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
		if d == "" {
			continue
		}
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// AppMgrTerminalRetention bounds how long an ApplicationManager is allowed to
// linger in a safely-deletable terminal state (Uninstalled / InstallingCanceled
// / PendingCanceled / DownloadingCanceled / DownloadFailed)
// before the GC controller reclaims it. The retention gives operators a window
// to inspect the failure reason / op record and gives the install-failure
// cleanup helper plenty of time to converge the rare NS-finalizer-stuck case
// before the AM disappears. 60min is conservative enough for both; the
// retention can be overridden at runtime via the APPMGR_TERMINAL_RETENTION
// env var on the controller pod.
var AppMgrTerminalRetention = func() time.Duration {
	if v := os.Getenv("APPMGR_TERMINAL_RETENTION"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 60 * time.Minute
}()

type ResourceConditionType string

const (
	DiskPressure             ResourceConditionType = "DiskPressure"
	SystemCPUPressure        ResourceConditionType = "SystemCPUPressure"
	SystemMemoryPressure     ResourceConditionType = "SystemMemoryPressure"
	SystemGPUNotAvailable    ResourceConditionType = "SystemGPUNotAvailable"
	SystemGPUPressure        ResourceConditionType = "SystemGPUPressure"
	K8sRequestCPUPressure    ResourceConditionType = "K8sReqeustCPUPressure"
	K8sRequestMemoryPressure ResourceConditionType = "K8sRequestMemoryPressure"
	UserCPUPressure          ResourceConditionType = "UserCPUPressure"
	UserMemoryPressure       ResourceConditionType = "UserMemoryPressure"
	// Cluster*Insufficient are emitted by clusterCapacityValidator and
	// indicate the app's declared requirement exceeds the cluster's
	// total (schedulable) capacity, irrespective of current usage. This
	// is the "the cluster physically cannot host this app" case and
	// should be distinguished from K8sRequest*Pressure (which means
	// "current allocatable - already-scheduled requests is too small").
	ClusterCPUInsufficient    ResourceConditionType = "ClusterCPUInsufficient"
	ClusterMemoryInsufficient ResourceConditionType = "ClusterMemoryInsufficient"
	ClusterDiskInsufficient   ResourceConditionType = "ClusterDiskInsufficient"
	MetricsUnavailable        ResourceConditionType = "MetricsUnavailable"

	// ComputeAllocationFailed is emitted by computeAllocationValidator
	// when compute.AllocateForInstall cannot place the app's
	// workloads on any node under the selected GPU mode (or the
	// underlying scheduler returns an error). The downstream install
	// path uses this to land the app in `stopped` with
	// AppUnschedulable as the user-facing reason.
	ComputeAllocationFailed ResourceConditionType = "ComputeAllocationFailed"
	GPUSelectionRequired                          = "GPUSelectionRequired"
	// ComputeModeUnavailable is emitted by computeModeValidator when the
	// app's selected GPU/compute mode has no runnable placement on the
	// cluster (compute.AppInstallable returned false).
	ComputeModeUnavailable ResourceConditionType = "ComputeModeUnavailable"
	// NodePressure is emitted by nodePressureValidator when no single
	// node can take the app's CPU/memory request while staying under the
	// pressure threshold.
	NodePressure ResourceConditionType = "NodePressure"

	DiskPressureMessage              string = "Insufficient disk space. Unable to %s the application. Please stop other running applications to free up storage."
	SystemCPUPressureMessage         string = "Insufficient system CPU. Unable to %s the application. Please stop other running applications to free up resources."
	SystemMemoryPressureMessage      string = "Insufficient system memory. Unable to %s the application. Please stop other running applications to free up memory."
	SystemGPUNotAvailableMessage     string = "No available GPU found. Unable to %s the application."
	SystemGPUPressureMessage         string = "Available GPU is insufficient to %s this application. The requested GPU memory cannot exceed the maximum GPU memory of the node."
	K8sRequestCPUPressureMessage     string = "Available CPU is insufficient to %s this application. Please stop other applications to free up resources."
	K8sRequestMemoryPressureMessage  string = "Available memory is insufficient to %s this application. Please stop other applications to free up resources."
	UserCPUPressureMessage           string = "Insufficient user CPU. Unable to %s the application. Please stop other running applications to free up resources."
	UserMemoryPressureMessage        string = "Insufficient user memory. Unable to %s the application. Please stop other running applications to free up memory."
	ClusterCPUInsufficientMessage    string = "Cluster total schedulable CPU is smaller than the app's request. Unable to %s this application."
	ClusterMemoryInsufficientMessage string = "Cluster total schedulable memory is smaller than the app's request. Unable to %s this application."
	ClusterDiskInsufficientMessage   string = "Cluster total schedulable ephemeral storage is smaller than the app's request. Unable to %s this application."
	MetricsUnavailableMessage        string = "Resource metrics are temporarily unavailable. Unable to %s the application. Please try again later."
)

func (rct ResourceConditionType) String() string {
	return string(rct)
}

type ResourceType string

const (
	Disk     ResourceType = "disk"
	CPU      ResourceType = "cpu"
	Memory   ResourceType = "memory"
	GPU      ResourceType = "gpu"
	Hardware ResourceType = "hardware"
	Compute  ResourceType = "compute"
	Node     ResourceType = "node"
)

func (rt ResourceType) String() string {
	return string(rt)
}

func init() {
	flag.StringVar(&APIServerListenAddress, "listen", ":6755",
		"app-service listening address")
	flag.StringVar(&WebhookServerListenAddress, "webhook-listen", ":8433",
		"webhook listening address")
	flag.StringVar(&KubeSphereAPIHost, "ks-apiserver", "ks-apiserver.kubesphere-system",
		"kubesphere api server")

	url := os.Getenv("CHART_REPO_URL")
	if url != "" {
		CHART_REPO_URL = url
	}

	if wl := os.Getenv("REMOTE_OPTIONS_DOMAIN_WHITELIST"); wl != "" {
		domains := make([]string, 0)
		for _, d := range strings.Split(wl, ",") {
			if d = strings.TrimSpace(d); d != "" {
				domains = append(domains, d)
			}
		}
		if len(domains) > 0 {
			RemoteOptionsDomainWhitelist = domains
		}
	}
}
