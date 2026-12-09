package webhook

import (
	"context"
	"crypto"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshoutagent"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/provider"
	"github.com/beclab/Olares/framework/app-service/pkg/sandbox/sidecar"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/uniauth"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/pkg/generated/clientset/versioned"

	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	"github.com/emicklei/go-restful/v3"
	"github.com/google/uuid"
	"github.com/thoas/go-funk"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

var (
	errEmptyAdmissionRequestBody = fmt.Errorf("empty request admission request body")

	// codecs is the codec factory used by the deserializer.
	codecs = serializer.NewCodecFactory(runtime.NewScheme())

	// Deserializer is used to decode the admission request body.
	Deserializer = codecs.UniversalDeserializer()

	// UUIDAnnotation uuid key for annotation.
	UUIDAnnotation = "sidecar.bytetrade.io/proxy-uuid"
)

// Webhook used to implement a webhook.
type Webhook struct {
	caFile              string
	registrationContext context.Context
	kubeClient          kubernetes.Interface
	dynamicClient       versioned.Interface
	allocationClient    dynamic.Interface
}

// New create a webhook client.
func New(config *rest.Config) (*Webhook, error) {
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	dynamicClient, err := versioned.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	allocationClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, err
	}

	return &Webhook{
		kubeClient:       client,
		dynamicClient:    dynamicClient,
		allocationClient: allocationClient,
	}, nil
}

// GetAppConfig get app config by namespace.
func (wh *Webhook) GetAppConfig(namespace string) (appMgr *v1alpha1.ApplicationManager, appConfig *appcfg.ApplicationConfig, isShared, isSharedApp bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), appConfigLookupTimeout)
	defer cancel()
	return GetAppConfigForNamespace(ctx, wh.dynamicClient, wh.kubeClient, namespace)
}

// appConfigLookupTimeout bounds the API reads behind one admission
// lookup, so a slow API server fails the lookup instead of holding the
// admission request until the webhook's own deadline.
const appConfigLookupTimeout = 10 * time.Second

const nsOwnerLabel = "bytetrade.io/ns-owner"

// candidateAppNames returns the app names an ApplicationManager for
// namespace could carry, derived from the namespace naming rules:
// {app}-{owner} for a per-user app, {app}-shared for a shared app and
// {app}-middleware for a middleware. An ApplicationManager is named
// {namespace}-{app} (FmtAppMgrName), so each candidate is one direct Get.
// user-space-* holds several system apps and derives nothing.
func candidateAppNames(ns *corev1.Namespace) []string {
	if ns == nil {
		return nil
	}
	name := ns.Name
	owner := strings.TrimSpace(ns.Labels[nsOwnerLabel])
	if strings.HasPrefix(name, "user-space-") {
		return nil
	}
	var out []string
	add := func(suffix string) {
		if suffix == "" || !strings.HasSuffix(name, suffix) {
			return
		}
		if app := strings.TrimSuffix(name, suffix); app != "" && !slices.Contains(out, app) {
			out = append(out, app)
		}
	}
	if owner != "" {
		add("-" + owner)
	}
	add("-shared")
	add("-middleware")
	return out
}

// directAppManager looks up the ApplicationManager for namespace by name
// instead of listing every one. It returns nil when no candidate matches,
// and the caller falls back to the full list.
func directAppManager(ctx context.Context, appClient versioned.Interface, ns *corev1.Namespace) (*v1alpha1.ApplicationManager, error) {
	for _, app := range candidateAppNames(ns) {
		am, err := appClient.AppV1alpha1().ApplicationManagers().Get(ctx, ns.Name+"-"+app, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if am.Spec.AppNamespace == ns.Name && (am.Spec.Type == v1alpha1.App || am.Spec.Type == v1alpha1.Middleware) {
			return am, nil
		}
	}
	return nil, nil
}

// GetAppConfigForNamespace resolves the application that owns namespace,
// returning api.ErrApplicationManagerNotFound when the namespace belongs
// to no application.
//
// Both reads go straight to the API server rather than through an
// informer cache. Admission decides what a pod becomes at the moment it
// is created, and an app's pods can follow its ApplicationManager or its
// namespace labels by milliseconds; reading a stale cache would silently
// treat a just-installed app as belonging to nothing.
//
// It is a package-level function taking the clients explicitly so callers
// that hold clients but not a *Webhook -- notably the runasuser admission
// path -- resolve namespaces through this exact logic instead of a
// parallel reimplementation that would drift. The parameters are the
// client interfaces rather than the concrete clientsets so tests can
// inject the generated fakes.
func GetAppConfigForNamespace(ctx context.Context, appClient versioned.Interface, kubeClient kubernetes.Interface, namespace string) (
	appMgr *v1alpha1.ApplicationManager, appConfig *appcfg.ApplicationConfig, isShared, isSharedApp bool, err error) {
	ns, err := kubeClient.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		klog.Error("failed to get namespace, namespace=", namespace, " err=", err)
		return nil, nil, false, false, err
	}
	return getAppConfigForNamespace(ctx, appClient, ns, false)
}

func getAppConfigForNamespace(ctx context.Context, appClient versioned.Interface, ns *corev1.Namespace, includeSubcharts bool) (
	appMgr *v1alpha1.ApplicationManager, appConfig *appcfg.ApplicationConfig, isShared, isSharedApp bool, err error) {
	namespace := ns.Name
	// Fast path: the ApplicationManager named after this namespace. It
	// is still a live read, so a just-installed app is found as before.
	am, err := directAppManager(ctx, appClient, ns)
	if err != nil {
		return nil, nil, false, false, err
	}
	if am != nil {
		var cfg appcfg.ApplicationConfig
		if err := json.Unmarshal([]byte(am.Spec.Config), &cfg); err != nil {
			return nil, nil, false, false, err
		}
		isShared, isSharedApp = resolveSharedFlags(ns, am)
		return am, &cfg, isShared, isSharedApp, nil
	}

	// Slow path: namespaces whose app the name does not reveal
	// (user-space-*, a shared server namespace of another app).
	list, err := appClient.AppV1alpha1().ApplicationManagers().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, false, false, err
	}
	sorted := list.Items
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[j].CreationTimestamp.Before(&sorted[i].CreationTimestamp)
	})

	refAppName := ns.Labels[constants.ApplicationNameLabel]
	installedUser := ns.Labels[constants.ApplicationInstallUserLabel]

	var appconfig appcfg.ApplicationConfig
	for i := range sorted {
		a := sorted[i]
		switch {
		case a.Spec.AppNamespace == namespace && (a.Spec.Type == v1alpha1.App || a.Spec.Type == v1alpha1.Middleware),
			// shared server namespace
			ns.Labels["bytetrade.io/ns-shared"] == "true" && a.Spec.AppName == refAppName && a.Spec.AppOwner == installedUser &&
				(a.Spec.Type == v1alpha1.App || a.Spec.Type == v1alpha1.Middleware),
			includeSubcharts && meshinagent.InstalledAppOwnsNamespace(ns, &a):
			err = json.Unmarshal([]byte(a.Spec.Config), &appconfig)
			if err != nil {
				return nil, nil, false, false, err
			}
			// isShared keeps the legacy heuristic (ws/upload/oes/mesh-out/appkey).
			// isSharedApp is the union source for mesh-in only (v2 heuristic + v3 labels).
			isShared, isSharedApp = resolveSharedFlags(ns, &a)
			return &a, &appconfig, isShared, isSharedApp, nil
		}
	}
	return nil, nil, false, false, api.ErrApplicationManagerNotFound
}

// resolveSharedFlags returns legacy isShared (admission sidecars other than mesh-in)
// and isSharedApp (mesh-in only). Union: ApplicationManager / Namespace app-shared
// labels or the v2 ns-shared + name-label heuristic.
func resolveSharedFlags(ns *corev1.Namespace, mgr *v1alpha1.ApplicationManager) (isShared, isSharedApp bool) {
	if ns == nil || mgr == nil {
		return false, false
	}
	refAppName := ""
	if ns.Labels != nil {
		refAppName = ns.Labels[constants.ApplicationNameLabel]
	}
	sharedNamespace := ""
	if ns.Labels != nil {
		sharedNamespace = ns.Labels["bytetrade.io/ns-shared"]
	}
	legacyShared := sharedNamespace == "true" && mgr.Spec.AppName == refAppName
	return legacyShared, appcfg.IsShared(mgr) || appcfg.IsShared(ns) || legacyShared
}

// GetAdmissionRequestBody returns admission request body.
func (wh *Webhook) GetAdmissionRequestBody(req *restful.Request, resp *restful.Response) ([]byte, bool) {
	emptyBodyError := func() ([]byte, bool) {
		klog.Error("Failed to read admission request body err=body is empty")
		api.HandleBadRequest(resp, req, errEmptyAdmissionRequestBody)
		return nil, false
	}

	if req.Request.Body == nil {
		return emptyBodyError()
	}

	admissionRequestBody, err := ioutil.ReadAll(req.Request.Body)
	if err != nil {
		api.HandleInternalError(resp, req, err)
		klog.Errorf("Failed to  read admission request body; Responded to admission request with HTTP=%v err=%v", http.StatusInternalServerError, err)
		return admissionRequestBody, false
	}

	if len(admissionRequestBody) == 0 {
		return emptyBodyError()
	}

	return admissionRequestBody, true
}

// CreatePatch create a patch for a pod.
func (wh *Webhook) CreatePatch(
	ctx context.Context,
	pod *corev1.Pod,
	req *admissionv1.AdmissionRequest,
	proxyUUID uuid.UUID, injectPolicy, injectMeshInAgent, injectMeshOutAgent bool,
	injectSharedPod *bool,
	appmgr *v1alpha1.ApplicationManager,
	appConfig *appcfg.ApplicationConfig,
	perms []appcfg.ProviderPermission,
) ([]byte, error) {
	isInjected, prevUUID := isInjectedPod(pod)

	alreadyHasMeshIn := meshinagent.HasNativeMeshIn(pod)

	if injectMeshInAgent && !alreadyHasMeshIn {
		// Conf is materialized at sidecar start (base64 → /tmp/mesh-in); do not
		// mount an emptyDir over /etc/nginx (would hide image modules path).
		viewer := ""
		if appConfig != nil {
			viewer = appConfig.OwnerName
		}
		pod.Spec.Volumes = append(pod.Spec.Volumes,
			meshinagent.JWTSecretVolume(),
			meshinagent.CertsVolumeForViewer(viewer),
			meshinagent.SharedHostsVolume(),
		)
		gatewayIPs := wh.lookupMeshInGatewayIPs(ctx)
		meshinagent.InsertNativeMeshIn(pod, gatewayIPs)
		// ARCH S6: mesh-in and linkerd-proxy share the same admission predicate.
		if mesh.ShouldInjectLinkerdProxy(injectMeshInAgent) {
			mesh.AnnotatePodForLinkerdInject(pod, true)
			klog.Infof("mesh-xport: annotate pod=%s/%s linkerd.io/inject=enabled", req.Namespace, pod.Name)
		}
	}

	if isInjected || alreadyHasMeshIn {
		// TODO: force mutate
		klog.Infof("Pod is injected with uuid=%s namespace=%s", prevUUID, req.Namespace)
		mesh.HardenLinkerdProxyAdminProbes(pod)
		sidecar.ApplyNestedIfaceBypass(pod)
		if err := wh.patchProbeHeaders(ctx, pod); err != nil {
			klog.Errorf("Failed to patch probe headers for already-injected pod=%s/%s err=%v", pod.Namespace, pod.Name, err)
			return nil, err
		}
		return makePatches(req, pod)
	}

	// inject sidecar only for the app's namespace
	if req.Namespace == appmgr.Spec.AppNamespace {
		if pod.Spec.Volumes == nil {
			pod.Spec.Volumes = []corev1.Volume{}
		}

		if injectMeshOutAgent {
			pod.Spec.Volumes = append(pod.Spec.Volumes, meshoutagent.SATokenVolume(), meshoutagent.ConfVolume())
			pod.Spec.InitContainers = append(pod.Spec.InitContainers, meshoutagent.InitContainerSpec())
			pod.Spec.Containers = append(pod.Spec.Containers, meshoutagent.ContainerSpec())
		}
	} // end of inject sidecar

	// The macvlan bypass must stay behind every iptables writer in the init
	// sequence (mesh-in agent iptables is appended above, linkerd-init comes
	// from a later admission pass), so re-place it after the sidecar block.
	injectMacvlanBypass, err := wh.ShouldInjectMacvlanInit(ctx, pod, req.Namespace)
	if err != nil {
		klog.Errorf("macvlan-bypass: failed to evaluate injection for pod=%s/%s err=%v", req.Namespace, pod.Name, err)
		return nil, err
	}
	if injectMacvlanBypass {
		sidecar.EnsureMacvlanBypassLast(pod)
	}
	if sidecar.ApplyNestedIfaceBypass(pod) {
		klog.Infof("nested-iface-bypass: inject pod=%s/%s", req.Namespace, pod.Name)
	}

	if injectSharedPod != nil {
		if *injectSharedPod {
			if pod.Labels == nil {
				pod.Labels = make(map[string]string)
			}
			pod.Labels[constants.AppSharedEntrancesLabel] = "true"
		} else {
			if pod.Labels != nil {
				delete(pod.Labels, constants.AppSharedEntrancesLabel)
			}
		}
	}

	if pod.Annotations == nil {
		pod.Annotations = make(map[string]string)
	}
	pod.Annotations[UUIDAnnotation] = proxyUUID.String()

	// Avoid kubelet httpGet to PodIP:4191 (stolen by in-pod DNAT on virt workloads).
	mesh.HardenLinkerdProxyAdminProbes(pod)

	// add header to probes
	if err := wh.patchProbeHeaders(ctx, pod); err != nil {
		klog.Errorf("Failed to patch probe headers for pod=%s/%s err=%v", pod.Namespace, pod.Name, err)
		return nil, err
	}
	return makePatches(req, pod)
}

// IsSystemHTTPBackend uses the same Services as the per-user gateway routes.
func (wh *Webhook) IsSystemHTTPBackend(ctx context.Context, pod *corev1.Pod, namespace string) (bool, error) {
	if !security.IsUserSpaceNamespaces(namespace) {
		return false, nil
	}
	for _, backend := range gateway.SystemPlaneServices {
		matches, err := wh.isAppEntrancePod(ctx, "system plane", backend.Service, pod, namespace)
		if err != nil || matches {
			return matches, err
		}
	}
	return false, nil
}

func (wh *Webhook) ConfigurePodHTTPMesh(ctx context.Context, pod *corev1.Pod, namespace string, eligible, injectMeshIn bool) (bool, error) {
	ns, err := wh.kubeClient.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	inbound := mesh.HTTPMeshNamespaceInboundPolicy(ns)
	if inbound != "" {
		if pod.Annotations == nil {
			pod.Annotations = make(map[string]string)
		}
		pod.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] = "true"
	}
	return mesh.ConfigurePodHTTPMeshWithInbound(pod, namespace, uniauth.HTTPMeshWave,
		os.Getenv("OLARES_LINKERD_OPAQUE_PORTS"), eligible, injectMeshIn, inbound)
}

// PatchMeshOnly emits mesh and probe changes for pods without other sidecar work.
func (wh *Webhook) PatchMeshOnly(
	ctx context.Context,
	req *admissionv1.AdmissionRequest,
	pod *corev1.Pod,
	meshConfigured bool,
) (patchBytes []byte, patched bool, err error) {
	changed := mesh.HardenLinkerdProxyAdminProbes(pod) || meshConfigured
	if sidecar.ApplyNestedIfaceBypass(pod) {
		changed = true
		klog.Infof("nested-iface-bypass: inject (probe-only) pod=%s/%s", req.Namespace, pod.Name)
	}
	if !changed {
		return nil, false, nil
	}
	if pod.Annotations[UUIDAnnotation] != "" {
		if err := wh.patchProbeHeaders(ctx, pod); err != nil {
			klog.Errorf("Failed to patch probe headers after Linkerd hardening for pod=%s/%s err=%v", pod.Namespace, pod.Name, err)
			return nil, false, err
		}
	}
	patchBytes, err = makePatches(req, pod)
	if err != nil {
		klog.Errorf("Failed to build patch after linkerd harden pod=%s/%s err=%v", pod.Namespace, pod.Name, err)
		return nil, false, err
	}
	return patchBytes, true, nil
}

func (wh *Webhook) shouldInjectEnvoySidecar(ctx context.Context, injectPolicy bool, appConfig *appcfg.ApplicationConfig, pod *corev1.Pod) bool {
	// R1 does not blanket-retire outbound oes when Linkerd is ready
	// (ShouldSkipEnvoySidecar stays false until L2-c). Shared-caller skip is
	// applied in CreatePatch via ShouldSkipOesForSharedCaller.
	_ = ctx
	if appConfig == nil {
		return injectPolicy
	}
	return injectPolicy || len(appConfig.PodsSelectors) == 0 || wh.isSelected(appConfig.PodsSelectors, pod)
}

func (wh *Webhook) shouldSkipInboundEntranceSidecar(ctx context.Context, appConfig *appcfg.ApplicationConfig, ns, entranceName string) (bool, error) {
	if appConfig == nil || wh == nil || wh.kubeClient == nil {
		return false, nil
	}
	applicationName, err := apputils.FmtAppMgrName(appConfig.AppName, appConfig.OwnerName, ns)
	if err != nil {
		return false, err
	}
	app, err := wh.dynamicClient.AppV1alpha1().Applications().Get(ctx, applicationName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	if appid == "" {
		return false, nil
	}
	srrName := gateway.ResourceNameForEntranceApp(appid, entranceName)
	return mesh.ShouldSkipInboundEntranceSidecar(ctx, wh.kubeClient, app.Spec.Namespace, srrName), nil
}

func (wh *Webhook) getProbeUA(ctx context.Context, pod *corev1.Pod) (string, error) {
	secret, err := wh.kubeClient.CoreV1().Secrets("os-framework").Get(ctx, "authelia-secrets", metav1.GetOptions{})
	if err != nil {
		klog.Errorf("Failed to get authelia-secrets in os-framework namespace err=%v", err)
		return "", err
	}
	signSecret, ok := secret.Data["probe_secret"]
	if !ok {
		klog.Errorf("Failed to get probe_secret in authelia-secrets")
		return "", fmt.Errorf("probe-secret not found in authelia-secrets")
	}

	uuid := pod.Annotations[UUIDAnnotation]
	MD5 := func(str string) string {
		h := crypto.MD5.New()
		h.Write([]byte(str))
		return hex.EncodeToString(h.Sum(nil))
	}
	sign := MD5(uuid + string(signSecret))
	return fmt.Sprintf("%s/%s", uuid, sign), nil
}

func (wh *Webhook) patchProbeHeaders(ctx context.Context, pod *corev1.Pod) error {
	const UA_HEADER = "User-Agent"
	ua, err := wh.getProbeUA(ctx, pod)
	if err != nil {
		klog.Errorf("Failed to get probe UA for pod=%s/%s err=%v", pod.Namespace, pod.Name, err)
		return err
	}

	setProbeUA := func(action *corev1.HTTPGetAction) {
		for i, h := range action.HTTPHeaders {
			if h.Name == UA_HEADER {
				action.HTTPHeaders[i].Value = ua
				return
			}
		}

		// not found, add new header
		action.HTTPHeaders = append(action.HTTPHeaders, corev1.HTTPHeader{
			Name:  UA_HEADER,
			Value: ua,
		})
	}

	for _, c := range pod.Spec.Containers {
		if c.LivenessProbe != nil && c.LivenessProbe.HTTPGet != nil {
			setProbeUA(c.LivenessProbe.HTTPGet)
		}
		if c.ReadinessProbe != nil && c.ReadinessProbe.HTTPGet != nil {
			setProbeUA(c.ReadinessProbe.HTTPGet)
		}
		if c.StartupProbe != nil && c.StartupProbe.HTTPGet != nil {
			setProbeUA(c.StartupProbe.HTTPGet)
		}
	}

	return nil
}

// PatchAdmissionResponse returns an admission response with patch data.
func (wh *Webhook) PatchAdmissionResponse(resp *admissionv1.AdmissionResponse, patchBytes []byte) {
	resp.Patch = patchBytes
	pt := admissionv1.PatchTypeJSONPatch
	resp.PatchType = &pt
}

// AdmissionError wraps error as AdmissionResponse
func (wh *Webhook) AdmissionError(uid types.UID, err error) *admissionv1.AdmissionResponse {
	return &admissionv1.AdmissionResponse{
		UID: uid,
		Result: &metav1.Status{
			Message: err.Error(),
		},
	}
}

// MustInject checks which inject operation should do for a pod.
func (wh *Webhook) MustInject(ctx context.Context, pod *corev1.Pod, namespace string) (
	injectPolicy, injectMeshInAgent, injectMeshOutAgent bool, injectSharedPod *bool, perms []appcfg.ProviderPermission,
	appConfig *appcfg.ApplicationConfig, appMgr *v1alpha1.ApplicationManager, err error) {
	var isShared bool

	perms = make([]appcfg.ProviderPermission, 0)
	if !isNamespaceInjectable(namespace) {
		return
	}

	// TODO: uninject annotation

	// get appLabel from namespace
	ns, err := wh.kubeClient.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		klog.Errorf("Failed to get namespace=%s err=%v", namespace, err)
		return
	}

	var isSharedApp bool
	lookupCtx, cancel := context.WithTimeout(ctx, appConfigLookupTimeout)
	appMgr, appConfig, isShared, isSharedApp, err = getAppConfigForNamespace(lookupCtx, wh.dynamicClient, ns, true)
	cancel()
	if err != nil {
		if errors.Is(err, api.ErrApplicationManagerNotFound) {
			err = nil
		} else {
			klog.Errorf("Failed to get app config err=%v", err)
			return
		}
	}

	if appConfig == nil {
		klog.Infof("Unknown namespace=%s, do not inject", namespace)
		return
	}
	installedApp := meshinagent.InstalledAppOwnsNamespace(ns, appMgr)
	if namespace != appMgr.Spec.AppNamespace {
		injectMeshInAgent = installedApp
		return
	}
	if appConfig.IsMiddleware() {
		return
	}

	if !isShared {
		for _, p := range appConfig.Permission {
			klog.Info("found permission: ", p)
			if providerP, ok := p.([]interface{}); ok {
				for _, v := range providerP {
					provider := v.(map[string]interface{})
					var ns string
					if val, ok := provider["namespace"].(string); ok {
						ns = val
					}
					providerAppName := provider["appName"].(string)
					providerName := provider["providerName"].(string)
					perms = append(perms, appcfg.ProviderPermission{
						AppName:      providerAppName,
						Namespace:    ns,
						ProviderName: providerName,
					})

				}
			}

		}

		injectPolicy = false
		for _, e := range appConfig.Entrances {
			var isEntrancePod bool
			isEntrancePod, err = wh.isAppEntrancePod(ctx, appConfig.AppName, e.Host, pod, namespace)
			klog.Infof("entranceName=%s isEntrancePod=%v", e.Name, isEntrancePod)
			if err != nil {
				return false, false, false, nil, perms, nil, nil, err
			}

			if isEntrancePod {
				skip, skipErr := wh.shouldSkipInboundEntranceSidecar(ctx, appConfig, namespace, e.Name)
				if skipErr != nil {
					return false, false, false, nil, perms, nil, nil, skipErr
				}
				if !skip {
					injectPolicy = true
				}
				break
			}
		}
	} // end of non-shared namespace's pod

	for _, e := range appConfig.SharedEntrances {
		var isEntrancePod bool
		isEntrancePod, err = wh.isAppEntrancePod(ctx, appConfig.AppName, e.Host, pod, namespace)
		klog.Infof("entranceName=%s isEntrancePod=%v", e.Name, isEntrancePod)
		if err != nil {
			return false, false, false, nil, perms, nil, nil, err
		}

		if isEntrancePod {
			injectSharedPod = ptr.To(true)
			break
		}
	}

	// not a shared entrance pod, should not have the shared entrance label
	if injectSharedPod == nil && pod.Labels != nil {
		if v, ok := pod.Labels[constants.AppSharedEntrancesLabel]; ok && v == "false" {
			injectSharedPod = ptr.To(false)
		}
	}

	if installedApp {
		injectMeshInAgent = true
	} else {
		var declaresSharedCaller bool
		injectMeshInAgent, declaresSharedCaller, err = wh.shouldInjectMeshInAgent(ctx, appConfig, namespace, isSharedApp)
		if err != nil {
			return false, false, false, nil, perms, nil, nil, err
		}
		isEntrancePod := isSharedEntranceWorkload(injectSharedPod, pod.GetLabels())
		injectMeshInAgent = applyOutboundMeshInGate(injectMeshInAgent, isEntrancePod, declaresSharedCaller, pod.GetLabels())
	}
	injectMeshOutAgent = meshoutagent.ShouldInject(isShared, perms)
	return
}

// applyOutboundMeshInGate clears mesh-in when AllowOutboundMeshIn denies the pod.
func applyOutboundMeshInGate(injectMeshInAgent, isEntrancePod, declaresSharedCaller bool, podLabels map[string]string) bool {
	if !injectMeshInAgent {
		return false
	}
	if !meshinagent.AllowOutboundMeshIn(isEntrancePod, declaresSharedCaller, podLabels) {
		return false
	}
	return true
}

func (wh *Webhook) shouldInjectMeshInAgent(ctx context.Context, appConfig *appcfg.ApplicationConfig, ns string, isSharedApp bool) (inject bool, declaresSharedCaller bool, err error) {
	if appConfig == nil {
		return false, false, nil
	}
	applicationName, err := apputils.FmtAppMgrName(appConfig.AppName, appConfig.OwnerName, ns)
	if err != nil {
		return false, false, err
	}
	app, err := wh.dynamicClient.AppV1alpha1().Applications().Get(ctx, applicationName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, false, nil
		}
		return false, false, err
	}
	declaresSharedCaller = meshinagent.DeclaresSharedCaller(app.Spec.Settings)
	return meshinagent.ShouldInject(app, isSharedApp), declaresSharedCaller, nil
}

// lookupMeshInGatewayIPs returns the app-gateway-data ClusterIP for iptables -d.
// Empty means init falls back to the os-gateway Service DNS name.
func (wh *Webhook) lookupMeshInGatewayIPs(ctx context.Context) string {
	if wh == nil || wh.kubeClient == nil {
		return ""
	}
	ns := security.AppGatewayNamespace
	svc, err := wh.kubeClient.CoreV1().Services(ns).Get(ctx, meshinagent.GatewayDataServiceName, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			klog.Warningf("mesh-in: get %s/%s: %v", ns, meshinagent.GatewayDataServiceName, err)
		}
		klog.Warningf("mesh-in: gateway ClusterIP unavailable; iptables init will fall back to DNS")
		return ""
	}
	ip := strings.TrimSpace(svc.Spec.ClusterIP)
	if ip == "" || ip == corev1.ClusterIPNone {
		klog.Warningf("mesh-in: %s/%s has no ClusterIP; iptables init will fall back to DNS", ns, meshinagent.GatewayDataServiceName)
		return ""
	}
	klog.V(4).Infof("mesh-in: gateway ClusterIP %s from %s/%s", ip, ns, meshinagent.GatewayDataServiceName)
	return ip
}

// isSharedEntranceWorkload reports whether the pod is a Shared entrance (callee
// entrypoint). Prefer the Service-selector result from MustInject; also honor an
// existing shared-entrance label so mesh-in is not injected when selector lookup
// is temporarily unavailable.
func isSharedEntranceWorkload(injectSharedPod *bool, podLabels map[string]string) bool {
	if injectSharedPod != nil && *injectSharedPod {
		return true
	}
	if podLabels == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(podLabels[constants.AppSharedEntrancesLabel]), "true")
}

func (wh *Webhook) isAppEntrancePod(ctx context.Context, appname, host string, pod *corev1.Pod, namespace string) (bool, error) {
	service, err := wh.kubeClient.CoreV1().Services(namespace).Get(ctx, host, metav1.GetOptions{})
	if err != nil {
		klog.Errorf("Failed to get app service appName=%s host=%s err=%v", appname, host, err)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	if len(service.Spec.Selector) == 0 {
		return false, nil
	}

	selector, err := labels.ValidatedSelectorFromSet(service.Spec.Selector)
	if err != nil {
		klog.Errorf("Failed to get service selector appName=%s host=%s err=%v", appname, host, err)
		return false, err
	}

	return selector.Matches(labels.Set(pod.GetLabels())), nil
}

func isNamespaceInjectable(namespace string) bool {
	if security.IsUnderLayerNamespace(namespace) {
		return false
	}

	if security.IsOSSystemNamespace(namespace) {
		return false
	}

	if ok, _ := security.IsUserInternalNamespaces(namespace); ok {
		return false
	}

	return true
}

func isInjectedPod(pod *corev1.Pod) (bool, string) {
	if pod.Annotations != nil {
		if proxyUUID, ok := pod.Annotations[UUIDAnnotation]; ok {
			for _, c := range pod.Spec.Containers {
				if c.Name == constants.EnvoyContainerName {
					return true, proxyUUID
				}
			}
		}
	}

	for _, c := range pod.Spec.InitContainers {
		if c.Name == constants.SidecarInitContainerName {
			return true, ""
		}
	}

	return false, ""
}

func makePatches(req *admissionv1.AdmissionRequest, pod *corev1.Pod) ([]byte, error) {
	original := req.Object.Raw
	current, err := json.Marshal(pod)
	if err != nil {
		klog.Errorf("Failed to  marshal pod with UID=%s", pod.ObjectMeta.UID)
	}
	admissionResponse := admission.PatchResponseFromRaw(original, current)
	return json.Marshal(admissionResponse.Patches)
}

type patchOp struct {
	Op    string      `json:"op"`
	Path  string      `json:"path"`
	Value interface{} `json:"value,omitempty"`
}

var resourcePath = "/spec/template/spec/containers/%d/resources/limits"
var envPath = "/spec/template/spec/containers/%d/env/%s"
var runtimeClassPath = "/spec/template/spec/runtimeClassName"

type EnvKeyValue struct {
	Key   string
	Value string
}

// GPUResources is what the gpu-limit webhook injects for the app's compute
// mode. An empty Resource injects nothing.
type GPUResources struct {
	// Resource is the per-container device count resource.
	Resource string
	// Count is how many devices each container asks for; empty means 1.
	Count string
	// MemoryResource carries Memory, the per-container memory limit in the
	// form the device plugin expects. Either being empty skips it.
	MemoryResource string
	Memory         *string
	RuntimeClass   string
}

// CreatePatchForDeployment add gpu env for deployment and returns patch bytes.
func CreatePatchForDeployment(tpl *corev1.PodTemplateSpec, injectAll bool, injectContainer []string, gpu GPUResources, envKeyValues []EnvKeyValue) ([]byte, error) {
	patches, err := addGpuResourceLimits(tpl, injectAll, injectContainer, gpu)
	if err != nil {
		return []byte{}, err
	}
	patches = append(patches, addEnvToPatch(tpl, envKeyValues)...)
	return json.Marshal(patches)
}

// CreateCleanupPatchForDeployment scans the workload template for any
// GPU-related fields that may have been added by a previous run of the
// gpu-limit mutating webhook (nvidia.com/gpu, nvidia.com/gpumem,
// amd.com/gpu, amd.com/apu in both resources.limits and
// resources.requests, plus runtimeClassName="nvidia") and returns an
// RFC 6902 JSON Patch that removes them. Returns nil when nothing needs
// to be cleaned up.
//
// This is the counterpart of addGpuResourceLimits: when an app no longer
// needs GPU (e.g., its OlaresManifest dropped requiredGpu on upgrade),
// the inject path used to early-return without emitting any patch. Helm
// upgrade then preserves the previously-injected GPU keys as "live-only"
// fields via strategic merge, leaving stale resources on the pod. By
// emitting explicit remove ops the desired object that K8s sees no
// longer carries the GPU keys, so 3-way merge can drop them.
func CreateCleanupPatchForDeployment(tpl *corev1.PodTemplateSpec) ([]byte, error) {
	patches := removeGpuResources(tpl)
	if len(patches) == 0 {
		return nil, nil
	}
	return json.Marshal(patches)
}

// gpuResourceKeys lists every extended-resource key the gpu-limit
// webhook may have injected on a prior install: every ExtendedResource /
// MemoryResource of compute's mode capability table, plus keys that a mode
// no longer uses (gpu.intel.com/xe for discrete Intel before HAMi).
var gpuResourceKeys = []string{
	constants.NvidiaGPU,
	constants.NvidiaGPUMem,
	constants.AMDGPU,
	constants.AMDAPU,
	constants.IntelIGPU,
	constants.IntelGPU,
	constants.IntelVGPU,
	constants.IntelVGPUMem,
}

func IsGPUResourceKey(key string) bool {
	return slices.Contains(gpuResourceKeys, key)
}

// jsonPointerEscape escapes a string per RFC 6901 so it is safe to use
// as a JSON Pointer path segment. The order matters: "~" must be
// replaced before "/".
func jsonPointerEscape(s string) string {
	s = strings.ReplaceAll(s, "~", "~0")
	s = strings.ReplaceAll(s, "/", "~1")
	return s
}

func removeGpuResources(tpl *corev1.PodTemplateSpec) []patchOp {
	if tpl == nil {
		return nil
	}
	var patches []patchOp

	for i := range tpl.Spec.Containers {
		container := &tpl.Spec.Containers[i]
		for _, key := range gpuResourceKeys {
			resName := corev1.ResourceName(key)
			escaped := jsonPointerEscape(key)
			if _, ok := container.Resources.Limits[resName]; ok {
				patches = append(patches, patchOp{
					Op:   constants.PatchOpRemove,
					Path: fmt.Sprintf("/spec/template/spec/containers/%d/resources/limits/%s", i, escaped),
				})
			}
			if _, ok := container.Resources.Requests[resName]; ok {
				patches = append(patches, patchOp{
					Op:   constants.PatchOpRemove,
					Path: fmt.Sprintf("/spec/template/spec/containers/%d/resources/requests/%s", i, escaped),
				})
			}
		}
	}

	if tpl.Spec.RuntimeClassName != nil && *tpl.Spec.RuntimeClassName == "nvidia" {
		patches = append(patches, patchOp{
			Op:   constants.PatchOpRemove,
			Path: runtimeClassPath,
		})
	}

	return patches
}

func addGpuResourceLimits(tpl *corev1.PodTemplateSpec, injectAll bool, injectContainer []string, gpu GPUResources) (patch []patchOp, err error) {
	typeKey := gpu.Resource
	if typeKey == "" {
		klog.Warning("No gpu type selected, skip adding resource limits")
		return patch, nil
	}

	if gpu.RuntimeClass != "" {
		op := constants.PatchOpAdd
		if tpl.Spec.RuntimeClassName != nil {
			op = constants.PatchOpReplace
		}
		patch = append(patch, patchOp{
			Op:    op,
			Path:  runtimeClassPath,
			Value: gpu.RuntimeClass,
		})
	}
	injectMemory := gpu.MemoryResource != "" && gpu.Memory != nil && *gpu.Memory != ""
	count := gpu.Count
	if count == "" {
		count = "1"
	}

	for i := range tpl.Spec.Containers {
		container := tpl.Spec.Containers[i]
		if !injectAll && !funk.Contains(injectContainer, container.Name) {
			continue
		}

		if len(container.Resources.Limits) == 0 {
			limitsValues := map[string]interface{}{
				typeKey: count,
			}

			if injectMemory {
				limitsValues[gpu.MemoryResource] = *gpu.Memory
			}

			patch = append(patch, patchOp{
				Op:    constants.PatchOpAdd,
				Path:  fmt.Sprintf(resourcePath, i),
				Value: limitsValues,
			})

		} else {
			t := make(map[string]map[string]string)
			t["limits"] = map[string]string{}
			for k, v := range container.Resources.Limits {
				if IsGPUResourceKey(k.String()) {
					continue
				}
				t["limits"][k.String()] = v.String()
			}
			t["limits"][typeKey] = count
			if injectMemory {
				t["limits"][gpu.MemoryResource] = *gpu.Memory
			}
			patch = append(patch, patchOp{
				Op:    constants.PatchOpReplace,
				Path:  fmt.Sprintf(resourcePath, i),
				Value: t["limits"],
			})
		}

		// An extended resource request must equal its limit, so a request
		// left over from an earlier mode would block the pod.
		for _, key := range gpuResourceKeys {
			if _, ok := container.Resources.Requests[corev1.ResourceName(key)]; ok {
				patch = append(patch, patchOp{
					Op:   constants.PatchOpRemove,
					Path: fmt.Sprintf("/spec/template/spec/containers/%d/resources/requests/%s", i, jsonPointerEscape(key)),
				})
			}
		}
	}

	return patch, nil
}

func addEnvToPatch(tpl *corev1.PodTemplateSpec, envKeyValues []EnvKeyValue) (patch []patchOp) {
	for i := range tpl.Spec.Containers {
		container := tpl.Spec.Containers[i]

		envNames := make([]string, 0)
		if len(container.Env) == 0 {
			value := make([]map[string]string, 0)
			for _, e := range envKeyValues {
				if e.Value == "" {
					continue
				}
				envNames = append(envNames, e.Key)
				value = append(value, map[string]string{
					"name":  e.Key,
					"value": e.Value,
				})
			}
			op := patchOp{
				Op:    "add",
				Path:  fmt.Sprintf("/spec/template/spec/containers/%d/env", i),
				Value: value,
			}
			patch = append(patch, op)
		} else {
			for envIdx, env := range container.Env {
				for _, e := range envKeyValues {
					if e.Value == "" {
						continue
					}
					if env.Name == e.Key {
						envNames = append(envNames, env.Name)
						patch = append(patch, genPatchesForEnv(constants.PatchOpReplace, i, envIdx, e.Key, e.Value)...)
					}
				}
			}
		}
		for _, env := range envKeyValues {
			if !funk.Contains(envNames, env.Key) {
				patch = append(patch, genPatchesForEnv(constants.PatchOpAdd, i, -1, env.Key, env.Value)...)
			}
		}

	}

	return patch
}

func genPatchesForEnv(op string, containerIdx, envIdx int, name, value string) (patch []patchOp) {
	envIndexString := "-"
	if op == constants.PatchOpReplace {
		envIndexString = strconv.Itoa(envIdx)
	}
	patch = append(patch, patchOp{
		Op:   op,
		Path: fmt.Sprintf(envPath, containerIdx, envIndexString),
		Value: map[string]string{
			"name":  name,
			"value": value,
		},
	})
	return patch
}

func (wh *Webhook) getAppKeySecret(namespace string) (string, string, error) {
	config, err := ctrl.GetConfig()
	if err != nil {
		return "", "", err
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		return "", "", err
	}
	_, appConfig, isShared, _, err := wh.GetAppConfig(namespace)
	if err != nil {
		klog.Errorf("Failed to get app config err=%v", err)
		return "", "", err
	}

	if isShared {
		// shared namespace, no need to get appkey/secret
		return "", "", nil
	}

	apClient := provider.NewApplicationPermissionRequest(client)
	ap, err := apClient.Get(context.TODO(), "user-system-"+appConfig.OwnerName, appConfig.AppName, metav1.GetOptions{})
	if err != nil {
		return "", "", err
	}
	var appKey, appSecret string
	if ap != nil {
		appKey, _, _ = unstructured.NestedString(ap.Object, "spec", "key")
		appSecret, _, _ = unstructured.NestedString(ap.Object, "spec", "secret")
		return appKey, appSecret, nil
	}
	return "", "", errors.New("nil applicationpermission object")
}

func (wh *Webhook) isSelected(podSelectors []metav1.LabelSelector, pod *corev1.Pod) bool {
	for _, ps := range podSelectors {
		ls, err := metav1.LabelSelectorAsSelector(&ps)
		if err != nil {
			continue
		}
		selected := ls.Matches(labels.Set(pod.Labels))
		if selected {
			return true
		}
	}
	return false
}

// MacvlanInitContainerName is the name of the init container injected for pods
// that need to reply via eth0 in macvlan setups.
const MacvlanInitContainerName = constants.MacvlanReplyInitContainerName

// macvlanInitScript is the shell script run inside the macvlan-init container.
// It waits for an IPv4 address on eth0, then creates a dedicated routing table
// and a `from <pod-ip>` rule so that reply traffic is sent out via eth0
// instead of the default pod gateway.
const macvlanInitScript = `set -eu
TABLE=100
PRI=100
POD_IP=""
i=0
while [ "$i" -lt 30 ]; do
  POD_IP=$(ip -4 addr show dev eth0 2>/dev/null | awk '/inet /{print $2}' | cut -d/ -f1 | head -1)
  test -n "$POD_IP" && break
  i=$((i + 1))
  sleep 1
done
test -n "$POD_IP" || { echo "no eth0 address after wait"; exit 1; }
GW=$(ip -4 route show dev eth0 | awk '/^default/{print $3; exit}')
test -n "${GW:-}" || GW=169.254.1.1
ip -4 route replace default via "$GW" dev eth0 table "$TABLE"
if ip -4 rule list | grep -Fq "from $POD_IP lookup $TABLE"; then exit 0; fi
ip -4 rule add from "$POD_IP/32" lookup "$TABLE" priority "$PRI"
`

// GetMacvlanInitContainer returns the init container spec used to set up
// a dedicated routing table so that reply traffic flows back via eth0 for
// pods participating in a macvlan / overlay-gateway setup.
func GetMacvlanInitContainer() corev1.Container {
	runAsNonRoot := false
	allowPrivilegeEscalation := false
	runAsUser := int64(0)
	return corev1.Container{
		Name:            MacvlanInitContainerName,
		Image:           "docker.io/beclab/aboveos-busybox:1.37.0",
		ImagePullPolicy: corev1.PullIfNotPresent,
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:                &runAsUser,
			RunAsNonRoot:             &runAsNonRoot,
			AllowPrivilegeEscalation: &allowPrivilegeEscalation,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
				Add:  []corev1.Capability{"NET_ADMIN"},
			},
		},
		Command:                  []string{"sh", "-c", macvlanInitScript},
		Resources:                corev1.ResourceRequirements{},
		TerminationMessagePath:   "/dev/termination-log",
		TerminationMessagePolicy: corev1.TerminationMessageReadFile,
	}
}

// ShouldInjectMacvlanInit reports whether the macvlan init container should be
// injected for the given pod. It returns true only when the owning Application
// can be resolved from the pod's app name/owner labels and has
// `spec.settings.enableOverlayGateway == "true"`.
func (wh *Webhook) ShouldInjectMacvlanInit(ctx context.Context, pod *corev1.Pod, ns string) (bool, error) {
	if pod == nil || pod.Labels == nil {
		return false, nil
	}
	if pod.Labels[constants.ApplicationMacvlanInitLabel] != "true" {
		return false, nil
	}
	appName := pod.Labels[constants.ApplicationNameLabel]
	owner := pod.Labels[constants.ApplicationOwnerLabel]
	if appName == "" {
		klog.Infof("macvlan-init: skip pod=%s/%s missing app labels", ns, pod.Name)
		return false, nil
	}
	klog.Infof("ShouldInjectMacvlanInit: pod.Namespace: %s", ns)
	applicationName, err := apputils.FmtAppMgrName(appName, owner, ns)
	if err != nil {
		klog.Errorf("macvlan-init: failed to format application name app=%s owner=%s ns=%s err=%v", appName, owner, ns, err)
		return false, err
	}
	app, err := wh.dynamicClient.AppV1alpha1().Applications().Get(ctx, applicationName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			klog.Infof("macvlan-init: application=%s not found for pod=%s/%s", applicationName, ns, pod.Name)
			return false, nil
		}
		klog.Errorf("macvlan-init: failed to get application=%s err=%v", applicationName, err)
		return false, err
	}
	enabled := app.Spec.Settings["enableOverlayGateway"] == "true"
	if !enabled {
		klog.Infof("macvlan-init: application=%s enableOverlayGateway is not true, skip pod=%s/%s", applicationName, ns, pod.Name)
	}
	return enabled, nil
}

// CreateMacvlanInitPatch appends the macvlan init container and injects a
// collision-free, persisted MAC into the Multus network selection.
func (wh *Webhook) CreateMacvlanInitPatch(req *admissionv1.AdmissionRequest, pod *corev1.Pod) ([]byte, error) {
	return wh.CreateMacvlanInitPatchWithContext(context.Background(), req, pod)
}

func (wh *Webhook) CreateMacvlanInitPatchWithContext(ctx context.Context, req *admissionv1.AdmissionRequest, pod *corev1.Pod) ([]byte, error) {
	if req == nil {
		return nil, errEmptyAdmissionRequestBody
	}
	if pod == nil {
		return nil, errors.New("nil pod")
	}
	if err := wh.checkFixedMACUpgrade(ctx); err != nil {
		return nil, err
	}
	if err := wh.ensureMasterPlacement(ctx, pod); err != nil {
		return nil, err
	}
	mac, err := wh.ensureOverlayMAC(ctx, pod, req.DryRun != nil && *req.DryRun)
	if err != nil {
		return nil, err
	}
	if pod.Annotations == nil {
		pod.Annotations = make(map[string]string)
	}
	// Rebuild the selection wholesale: chart-authored values (extra networks,
	// a self-chosen MAC, legacy fields) never reach Multus.
	pod.Annotations[multusNetworksAnnotation] = platformMacvlanSelection(mac)
	delete(pod.Annotations, multusDefaultNetworkAnnotation)

	hasReplyInit := false
	for _, c := range pod.Spec.InitContainers {
		if c.Name == MacvlanInitContainerName {
			klog.Infof("macvlan-init: container already present in pod=%s/%s, skip", pod.Namespace, pod.Name)
			hasReplyInit = true
			break
		}
	}
	if !hasReplyInit {
		// Append after any existing init containers (e.g. sidecar wait-for /
		// render-envoy-config) so we run after them but still before the main
		// app containers.
		pod.Spec.InitContainers = append(pod.Spec.InitContainers, GetMacvlanInitContainer())
	}
	// Keep the iptables bypass last: routing setup above only touches ip rules,
	// while the bypass has to win the head of the nat/filter chains.
	sidecar.EnsureMacvlanBypassLast(pod)
	return makePatches(req, pod)
}

// StripMacvlanAnnotations removes every Multus network selection from a pod
// whose application is not entitled to the underlay network and returns the
// admission patch plus the keys that were removed. The pod itself stays
// admitted: losing an extra NIC is recoverable from the UI, a rejected pod is
// not.
func (wh *Webhook) StripMacvlanAnnotations(req *admissionv1.AdmissionRequest, pod *corev1.Pod) ([]byte, []string, error) {
	if req == nil {
		return nil, nil, errEmptyAdmissionRequestBody
	}
	if pod == nil {
		return nil, nil, errors.New("nil pod")
	}
	removed := stripMacvlanSelectionAnnotations(pod)
	if len(removed) == 0 {
		return nil, nil, nil
	}
	patch, err := makePatches(req, pod)
	if err != nil {
		return nil, removed, err
	}
	return patch, removed, nil
}

// RecordMacvlanEvent tells the user, through a namespaced Event on the pod,
// what the platform decided about its network selection. Admission dry runs
// must not leave side effects, so they only log.
func (wh *Webhook) RecordMacvlanEvent(ctx context.Context, pod *corev1.Pod, ns, reason, message string, dryRun bool) {
	if pod == nil {
		return
	}
	podName := pod.Name
	if podName == "" {
		podName = pod.GenerateName
	}
	if dryRun || wh.kubeClient == nil {
		klog.Infof("macvlan-event: pod=%s/%s reason=%s message=%q (not recorded)", ns, podName, reason, message)
		return
	}
	now := metav1.Now()
	event := &corev1.Event{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: strings.TrimSuffix(podName, "-") + "-overlay-",
			Namespace:    ns,
		},
		InvolvedObject: corev1.ObjectReference{
			Kind:       "Pod",
			APIVersion: "v1",
			Namespace:  ns,
			Name:       podName,
			UID:        pod.UID,
		},
		Reason:         reason,
		Message:        message,
		Type:           corev1.EventTypeWarning,
		Source:         corev1.EventSource{Component: "app-service"},
		FirstTimestamp: now,
		LastTimestamp:  now,
		Count:          1,
	}
	if _, err := wh.kubeClient.CoreV1().Events(ns).Create(ctx, event, metav1.CreateOptions{}); err != nil {
		klog.Warningf("macvlan-event: failed to record event pod=%s/%s reason=%s err=%v", ns, podName, reason, err)
	}
}

func (wh *Webhook) registrationCtx() context.Context {
	if wh.registrationContext != nil {
		return wh.registrationContext
	}
	return context.Background()
}

func (wh *Webhook) caPath() string {
	if wh.caFile != "" {
		return wh.caFile
	}
	return defaultCaPath
}
