package appinstaller

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"k8s.io/klog/v2"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/client/clientset"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/errcode"
	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/podhealth"
	"github.com/beclab/Olares/framework/app-service/pkg/tapr"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/pkg/generated/clientset/versioned"

	"github.com/emicklei/go-restful/v3"
	"github.com/go-resty/resty/v2"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
	helmrelease "helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var (
	systemServerHost = ""
	middlewareTypes  = []string{
		tapr.TypePostgreSQL.String(),
		tapr.TypeMongoDB.String(),
		tapr.TypeRedis.String(),
		tapr.TypeNats.String(),
		tapr.TypeMinio.String(),
		tapr.TypeRabbitMQ.String(),
		tapr.TypeElasticsearch.String(),
		tapr.TypeMariaDB.String(),
		tapr.TypeMySQL.String(),
		tapr.TypeClickHouse.String(),
	}
)

func init() {
	flag.StringVar(&systemServerHost, "system-server", "",
		"user's system-server host")
}

// HelmOpsInterface is an interface that defines operations related to helm chart.
type HelmOpsInterface interface {
	// Uninstall is the action for uninstall a release.
	Uninstall() error
	// Install is the action for install a release.
	Install() error
	// Upgrade is the action for upgrade a release.
	Upgrade() error
	// ApplyEnv upgrades only environment variables, reusing existing values.
	ApplyEnv() error
	// RollBack is the action for rollback a release.
	RollBack() error

	WaitForLaunch() (bool, error)

	// WaitForStartUp blocks until every pod owned by the app's workloads
	// reaches Ready, the context is cancelled, or a wait-step error
	// (e.g. ErrPodPending) is returned. Used by the two-phase install
	// flow after Scale(-1) to decide between Initializing and Stopped.
	WaitForStartUp() (bool, error)

	UninstallAll() error

	// Scale issues a helm upgrade that only overrides
	// .Values.workloads.<name>.replicaCount.
	//
	//   replicas >= 0: set every workload to this exact value (used for
	//                  scale-to-zero on stop and scale-to-zero by SetValues).
	//   replicas <  0: restore each workload to its manifest-declared count
	//                  (used when bringing the app back up after install,
	//                  resume, or post-upgrade pressure check).
	//
	// Not supported on v2 apps; HelmOpsV2.Scale returns an error so callers
	// must dispatch on appcfg.IsV2() before invoking.
	Scale(replicas int32) error
}

// Opt options for helm ops.
type Opt struct {
	Source             string
	MarketSource       string
	SkipWaitForStartUp bool
}

var _ HelmOpsInterface = &HelmOps{}

// HelmOps implements HelmOpsInterface.
type HelmOps struct {
	ctx          context.Context
	kubeConfig   *rest.Config
	actionConfig *action.Configuration
	app          *appcfg.ApplicationConfig
	settings     *cli.EnvSettings
	token        string
	//client       *kubernetes.Clientset
	//dyClient dynamic.Interface
	client  *clientset.ClientSet
	options Opt
}

func (h *HelmOps) install(values map[string]interface{}) error {
	_, err := h.status()
	if err == nil {
		return driver.ErrReleaseExists
	}
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return helm.InstallCharts(h.ctx, h.actionConfig, h.settings, h.app.AppName, h.app.ChartsName, h.app.RepoURL, h.app.Namespace, values)
	}
	return err
}

// InstallChart exposes the helm chart-install step so version-specific
// HelmOps wrappers (v3, ...) can reuse the v1 install pipeline while
// substituting other steps. Thin wrapper over the package-private install.
func (h *HelmOps) InstallChart(values map[string]interface{}) error {
	return h.install(values)
}

// NewHelmOps constructs a new helmOps.
func NewHelmOps(ctx context.Context, kubeConfig *rest.Config, app *appcfg.ApplicationConfig, token string, options Opt) (HelmOpsInterface, error) {
	actionConfig, settings, err := helm.InitConfig(kubeConfig, app.Namespace)
	if err != nil {
		return nil, err
	}

	client, err := clientset.New(kubeConfig)
	if err != nil {
		return nil, err
	}
	ops := &HelmOps{
		ctx:          ctx,
		kubeConfig:   kubeConfig,
		app:          app,
		actionConfig: actionConfig,
		settings:     settings,
		token:        token,
		client:       client,
		options:      options,
	}
	return ops, nil
}

// AddApplicationLabelsToDeployment add application label to deployment or statefulset.
//
// The body is split into two reusable steps:
//   - BuildDeploymentLabelPatchData prepares the in-memory patch payloads
//     (namespace labels and main-workload metadata).
//   - ApplyDeploymentLabelPatch issues the actual k8s patches.
//
// Version-specific wrappers (v3, ...) can call Build first, layer their own
// labels onto the returned maps, then call Apply so each resource is patched
// exactly once with the combined payload.
func (h *HelmOps) AddApplicationLabelsToDeployment() error {
	nsLabels, workloadPatchData := h.BuildDeploymentLabelPatchData()
	return h.ApplyDeploymentLabelPatch(nsLabels, workloadPatchData)
}

// BuildDeploymentLabelPatchData prepares the patch payloads for the
// namespace and the app's main workload (deployment, fallback statefulset).
//
// Both returned maps are mutable: callers (typically version-specific
// HelmOps wrappers) may add extra entries before handing them to
// ApplyDeploymentLabelPatch.
func (h *HelmOps) BuildDeploymentLabelPatchData() (nsLabels map[string]string, workloadPatchData map[string]interface{}) {
	nsLabels = map[string]string{
		"kubesphere.io/workspace": "system-workspace",
	}

	services := ToEntrancesLabel(h.app.Entrances)
	ports := ToAppTCPUDPPorts(h.app.Ports)
	tailScale := ToTailScale(h.app.TailScale)

	workloadLabels := map[string]string{
		constants.ApplicationNameLabel:       h.app.AppName,
		constants.ApplicationRawAppNameLabel: h.app.RawAppName,
		constants.ApplicationOwnerLabel:      h.app.OwnerName,
		constants.ApplicationTargetLabel:     h.app.Target,
		constants.ApplicationRunAsUserLabel:  strconv.FormatBool(h.app.RunAsUser),
		constants.ApplicationMiddlewareLabel: func() string {
			if h.app.Type == appv1alpha1.Middleware.String() {
				return "true"
			}
			return "false"
		}(),
	}
	// Stamp the clone origin on the workload so the Application controller can
	// propagate it onto the Application CR. Only set when the app was cloned;
	// a regular install leaves the label off the deployment.
	if h.app.ClonedFrom != "" {
		workloadLabels[constants.AppClonedFromKey] = h.app.ClonedFrom
	}
	// Stamp the chart owner on the workload so the Application controller can
	// propagate it onto the Application CR. Only set for uploaded apps; market
	// installs leave the label off the deployment (push events fall back to
	// the installing user via appcfg.GetChartOwner).
	if h.app.ChartOwner != "" {
		workloadLabels[constants.AppChartOwnerKey] = h.app.ChartOwner
	}

	workloadPatchData = map[string]interface{}{
		"metadata": map[string]interface{}{
			"labels": workloadLabels,
			"annotations": map[string]string{
				constants.ApplicationIconLabel:    h.app.Icon,
				constants.ApplicationTitleLabel:   h.app.Title,
				constants.ApplicationVersionLabel: h.app.Version,
				constants.ApplicationEntrancesKey: services,
				constants.ApplicationPortsKey:     ports,
				constants.ApplicationSourceLabel:  h.options.Source,
				constants.ApplicationTailScaleKey: tailScale,
				constants.ApplicationRequiredGPU:  h.app.RequiredGPU,
				constants.AppMarketSourceKey:      h.options.MarketSource,
			},
		},
	}
	return
}

// ApplyDeploymentLabelPatch sends the namespace and workload patches to the
// cluster. For middleware apps the KubeBlocks Cluster CR is also patched
// (existing behaviour). See BuildDeploymentLabelPatchData for the payload
// builder side.
func (h *HelmOps) ApplyDeploymentLabelPatch(nsLabels map[string]string, workloadPatchData map[string]interface{}) error {
	k8s, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		klog.Error("create kubernetes client error, ", err)
		return err
	}

	nsPatchBytes, err := json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{"labels": nsLabels},
	})
	if err != nil {
		klog.Errorf("marshal namespace label patch for %s err=%v", h.app.Namespace, err)
		return err
	}
	_, err = k8s.CoreV1().Namespaces().Patch(h.ctx, h.app.Namespace,
		types.MergePatchType, nsPatchBytes, metav1.PatchOptions{})
	if err != nil {
		klog.Errorf("patch namespace %s error %v", h.app.Namespace, err)
		return err
	}

	if h.app.Type == appv1alpha1.Middleware.String() {
		if err := h.tryToAddApplicationLabelsToCluster(); err != nil {
			return err
		}
	}

	patchByte, err := json.Marshal(workloadPatchData)
	if err != nil {
		klog.Errorf("Failed to marshal patch data %v", err)
		return err
	}
	patch := string(patchByte)

	// TODO: add ownerReferences of user
	deployment, err := k8s.AppsV1().Deployments(h.app.Namespace).Get(h.ctx, h.app.AppName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return h.tryToAddApplicationLabelsToStatefulSet(k8s, patch)
		}

		klog.Errorf("Failed to get deployment %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
		return err
	}

	_, err = k8s.AppsV1().Deployments(h.app.Namespace).Patch(h.ctx,
		deployment.Name,
		types.MergePatchType,
		[]byte(patch),
		metav1.PatchOptions{})

	if err != nil {
		klog.Errorf("Failed to patch deployment %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
		return err
	}
	return nil
}

func (h *HelmOps) tryToAddApplicationLabelsToCluster() error {
	// try to get kubeblocks cluster
	gvr := schema.GroupVersionResource{
		Group:    "apps.kubeblocks.io",
		Version:  "v1",
		Resource: "clusters",
	}

	patchData := map[string]interface{}{
		"metadata": map[string]interface{}{
			"labels": map[string]string{
				constants.ApplicationNameLabel:   h.app.AppName,
				constants.ApplicationOwnerLabel:  h.app.OwnerName,
				constants.ApplicationTargetLabel: h.app.Target,
			},
			"annotations": map[string]string{
				constants.ApplicationIconLabel:    h.app.Icon,
				constants.ApplicationTitleLabel:   h.app.Title,
				constants.ApplicationVersionLabel: h.app.Version,
				constants.ApplicationSourceLabel:  h.options.Source,
			},
		},
	}

	patchBytes, err := json.Marshal(patchData)
	if err != nil {
		klog.Errorf("Failed to marshal patch data for cluster %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
		return err
	}

	dyClient, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		klog.Errorf("Failed to create dynamic client: %v", err)
		return err
	}

	// check whether the cluster exists first
	_, err = dyClient.Resource(gvr).Namespace(h.app.Namespace).Get(h.ctx, h.app.AppName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		klog.Errorf("Failed to get cluster %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
		return err
	}

	_, err = dyClient.Resource(gvr).Namespace(h.app.Namespace).Patch(h.ctx, h.app.AppName, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	if err != nil {
		klog.Errorf("Failed to patch cluster %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
		return err
	}

	return nil
}

func (h *HelmOps) tryToAddApplicationLabelsToStatefulSet(k8s *kubernetes.Clientset, patch string) error {
	statefulSet, err := k8s.AppsV1().StatefulSets(h.app.Namespace).Get(h.ctx, h.app.AppName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}

		klog.Errorf("Failed to get statefulset %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
		return err
	}

	_, err = k8s.AppsV1().StatefulSets(h.app.Namespace).Patch(h.ctx,
		statefulSet.Name,
		types.MergePatchType,
		[]byte(patch),
		metav1.PatchOptions{})

	if err != nil {
		klog.Errorf("Failed to patch statefulset %s in namespace %s: %v", h.app.AppName, h.app.Namespace, err)
	}

	return err
}

func (h *HelmOps) status() (*helmrelease.Release, error) {
	statusClient := action.NewStatus(h.actionConfig)
	status, err := statusClient.Run(h.app.AppName)
	if err != nil {
		// Not found is the normal answer before an install.
		if errors.Is(err, driver.ErrReleaseNotFound) {
			klog.Infof("release %s not found", h.app.AppName)
		} else {
			klog.Errorf("Failed to get status for release %s: %v", h.app.AppName, err)
		}
		return nil, err
	}
	return status, nil
}

func (h *HelmOps) AddLabelToNamespaceForDependClusterApp() error {
	k8s, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		klog.Errorf("Failed to create kubernetes client: %v", err)
		return err
	}

	labels := map[string]string{
		constants.ApplicationClusterDep: h.app.AppName,
	}
	patchData := map[string]interface{}{"metadata": map[string]map[string]string{"labels": labels}}
	patchBytes, _ := json.Marshal(patchData)
	_, err = k8s.CoreV1().Namespaces().Patch(h.ctx, h.app.Namespace,
		types.MergePatchType, patchBytes, metav1.PatchOptions{})
	if err != nil {
		klog.Errorf("Failed to patch namespace %s with labels %v: %v", h.app.Namespace, labels, err)
		return err
	}
	return nil
}

func (h *HelmOps) userZone() (string, error) {
	return kubesphere.GetUserZone(h.ctx, h.app.OwnerName)
}

func (h *HelmOps) registerAppPerm(sa *string, ownerName string, perm []appcfg.PermissionCfg) (*appcfg.RegisterResp, error) {
	requires := make([]appcfg.PermissionRequire, 0, len(perm))
	for _, p := range perm {
		requires = append(requires, appcfg.PermissionRequire{
			ProviderAppName:   p.AppName,
			ProviderNamespace: appcfg.ProviderPermissionNamespace(p.ProviderPermission, ownerName),
			ServiceAccount:    sa,
			ProviderName:      p.ProviderName,
			ProviderDomain:    p.Domain,
		})
	}
	register := appcfg.PermissionRegister{
		App:   h.app.AppName,
		AppID: h.app.AppID,
		Perm:  requires,
	}

	url := fmt.Sprintf("http://%s/permission/v2alpha1/register", h.systemServerHost())
	client := resty.New()

	body, err := json.Marshal(register)
	if err != nil {
		klog.Errorf("Failed to marshal register request body: %v", err)
		return nil, err
	}

	klog.Infof("Sending app register request with body=%s url=%s", utils.PrettyJSON(string(body)), url)

	resp, err := client.SetTimeout(2*time.Second).R().
		SetHeader(restful.HEADER_ContentType, restful.MIME_JSON).
		SetAuthToken(h.token).
		SetBody(body).Post(url)
	if err != nil {
		klog.Errorf("Failed to make register request: %v", err)
		return nil, err
	}

	if resp.StatusCode() != 200 {
		dump, e := httputil.DumpRequest(resp.Request.RawRequest, true)
		if e == nil {
			klog.Errorf("Failed to get response body=%s url=%s", string(dump), url)
		}

		return nil, errors.New(string(resp.Body()))
	}

	var regResp appcfg.RegisterResp
	err = json.Unmarshal(resp.Body(), &regResp)
	if err != nil {
		klog.Errorf("Failed to unmarshal response body=%s err=%v", string(resp.Body()), err)
		return nil, err
	}

	return &regResp, nil
}

func (h *HelmOps) systemServerHost() string {
	if systemServerHost != "" {
		return systemServerHost
	}

	return fmt.Sprintf("system-server.user-system-%s", h.app.OwnerName)
}

func (h *HelmOps) selectNode() (node string, appCache, userspace string, err error) {
	k8s, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		klog.Errorf("Failed to create kubernetes client: %v", err)
		return "", "", "", err
	}

	bflPods, err := k8s.CoreV1().Pods(h.ownerNamespace()).List(h.ctx,
		metav1.ListOptions{LabelSelector: "tier=bfl"})
	if err != nil {
		klog.Errorf("Failed to list pods in namespace %s: %v", h.ownerNamespace(), err)
		return "", "", "", err
	}

	if len(bflPods.Items) > 0 {
		bfl := bflPods.Items[0]

		vols := bfl.Spec.Volumes
		if len(vols) < 1 {
			klog.Error("No volumes found in bfl pod")
			return "", "", "", errors.New("user space not found")
		}

		// find user space pvc
		for _, vol := range vols {
			if vol.Name == constants.UserAppDataDirPVC || vol.Name == constants.UserSpaceDirPVC {
				if vol.PersistentVolumeClaim != nil {
					// find user space path
					pvc, err := k8s.CoreV1().PersistentVolumeClaims(h.ownerNamespace()).Get(h.ctx,
						vol.PersistentVolumeClaim.ClaimName,
						metav1.GetOptions{})
					if err != nil {
						klog.Errorf("Failed to get PVC %s in namespace %s: %v", vol.PersistentVolumeClaim.ClaimName, h.ownerNamespace(), err)
						return "", "", "", err
					}

					pv, err := k8s.CoreV1().PersistentVolumes().Get(h.ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
					if err != nil {
						klog.Errorf("Failed to get PV %s: %v", pvc.Spec.VolumeName, err)
						return "", "", "", err
					}

					var path string
					if pv.Spec.Local != nil {
						path = pv.Spec.Local.Path
					}
					if path == "" {
						path = pv.Spec.HostPath.Path
					}

					switch vol.Name {
					case constants.UserAppDataDirPVC:
						appCache = path
					case constants.UserSpaceDirPVC:
						userspace = path
					}
				}
			}
		}

		if appCache == "" || userspace == "" {
			klog.Error("No user space or app cache found in bfl pod")
			return "", "", "", errors.New("user space not found")
		}

		return bfl.Spec.NodeName, appCache, userspace, nil
	}

	klog.Error("No bfl pod found in namespace", h.ownerNamespace())
	return "", "", "", errors.New("node not found")
}

func (h *HelmOps) ownerNamespace() string {
	return utils.UserspaceName(h.app.OwnerName)
}

func oidcValues(id, secret, userZone string) map[string]interface{} {
	return map[string]interface{}{
		"client": map[string]interface{}{
			"id":     id,
			"secret": secret,
		},
		"issuer": "https://auth." + userZone,
	}
}

func (h *HelmOps) createOIDCClient(values map[string]interface{}, userZone, namespace string) error {
	client, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}

	id := h.app.AppID + "." + h.app.OwnerName
	secret := utils.GetRandomCharacters()

	values["oidc"] = oidcValues(id, secret, userZone)

	oidcSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      constants.OIDCSecret,
			Namespace: namespace,
		},
		StringData: map[string]string{
			"id":     id,
			"secret": secret,
		},
	}
	_, err = client.CoreV1().Namespaces().Get(h.ctx, namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		ns := &corev1.Namespace{
			TypeMeta: metav1.TypeMeta{
				APIVersion: "v1",
				Kind:       "Namespace",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
				Labels: map[string]string{
					"name": namespace,
				},
			},
		}
		_, err = client.CoreV1().Namespaces().Create(h.ctx, ns, metav1.CreateOptions{})
		if err != nil {
			return err
		}
	}

	_, err = client.CoreV1().Secrets(namespace).Get(h.ctx, oidcSecret.Name, metav1.GetOptions{})
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
	} else {
		err = client.CoreV1().Secrets(namespace).Delete(h.ctx, oidcSecret.Name, metav1.DeleteOptions{})
		if err != nil {
			return err
		}
	}

	_, err = client.CoreV1().Secrets(namespace).Create(h.ctx, oidcSecret, metav1.CreateOptions{})
	if err != nil {
		klog.Error("create oidc secret error, ", err)
		return err
	}

	return nil
}

func (h *HelmOps) WaitForStartUp() (bool, error) {
	if h.options.Source == constants.StudioSource {
		time.Sleep(5 * time.Second)
		return true, nil
	}
	timer := time.NewTicker(1 * time.Second)
	// health fast-fails startup once a pod hits a condition that will not
	// self-heal and it persists past that signal's grace, instead of polling
	// until the outer installing TTL expires (which left CrashLoopBackOff apps
	// stuck ~30m).
	var health podhealth.GraceTracker
	for {
		select {
		case <-timer.C:
			startedUp, err := h.isStartUp()
			klog.Infof("wait for app %s start up", h.app.AppName)
			// Deliberately does NOT write AM.Status here. The Runner is the
			// sole writer; it lands Initializing from the handler that owns
			// the WorkloadReady this return produces. Writing it in-line
			// flips the AM out of Installing before that WorkloadReady is
			// routed, so the engine dispatches it against Initializing with
			// an unset initializing.phase and wedges on a hard error.
			if startedUp {
				return true, nil
			}
			if errors.Is(err, errcode.ErrPodPending) || errors.Is(err, errcode.ErrServerSidePodPending) {
				return false, err
			}

			if in, ok := h.podHealthInput(); ok {
				sig, fatal, started := health.Observe(podhealth.Run(in))
				if fatal {
					return false, fmt.Errorf("app %s failed to start up: %s", h.app.AppName, sig.Message)
				}
				if started {
					klog.Warningf("app %s pod-health signal (%s: %s); will fail startup if it persists for %s",
						h.app.AppName, sig.Reason, sig.Message, sig.Grace)
				}
			}

		case <-h.ctx.Done():
			// A nil error here is a successful startup. The installing
			// deadline cancels this poll, and the runner would then
			// land Initializing. Return the context error so a
			// deadline becomes TimeoutFired.
			klog.Infof("Waiting for app startup canceled appName=%s err=%v", h.app.AppName, h.ctx.Err())
			return false, h.ctx.Err()
		}
	}
}

func (h *HelmOps) isStartUp() (bool, error) {
	if h.app.IsV2() && h.app.IsMultiCharts() {
		rolled, err := h.workloadsRolledOut(h.serverNamespaces()...)
		if err != nil {
			return false, err
		}
		if !rolled {
			klog.Infof("v2 app %s server workloads not rolled out yet, waiting...", h.app.AppName)
			return false, nil
		}
		serverPods, err := h.findServerPods()
		if err != nil {
			return false, err
		}
		podNames := make([]string, 0)
		for _, p := range serverPods {
			podNames = append(podNames, p.Name)
		}
		klog.Infof("podSErvers: %v", podNames)

		serverStarted, err := h.checkIfStartup(serverPods, true)
		if err != nil {
			klog.Errorf("v2 app %s server pods not ready: %v", h.app.AppName, err)
			return false, err
		}

		if !serverStarted {
			klog.Infof("v2 app %s server pods not started yet, waiting...", h.app.AppName)
			return false, nil
		}

		klog.Infof("v2 app %s server pods started, checking client pods", h.app.AppName)
	}

	rolled, err := h.workloadsRolledOut(h.app.Namespace)
	if err != nil {
		return false, err
	}
	if !rolled {
		klog.Infof("app %s workloads not rolled out yet, waiting...", h.app.AppName)
		return false, nil
	}

	clientPods, err := h.findV1OrClientPods()
	if err != nil {
		return false, err
	}

	clientStarted, err := h.checkIfStartup(clientPods, false)
	if err != nil {
		return false, err
	}
	return clientStarted, nil
}

func (h *HelmOps) findAppSelectedPods() (*corev1.PodList, error) {
	var labelSelector string
	deployment, err := h.client.KubeClient.Kubernetes().AppsV1().Deployments(h.app.Namespace).
		Get(h.ctx, h.app.AppName, metav1.GetOptions{})

	if err == nil {
		labelSelector = metav1.FormatLabelSelector(deployment.Spec.Selector)
	}

	if apierrors.IsNotFound(err) {
		sts, err := h.client.KubeClient.Kubernetes().AppsV1().StatefulSets(h.app.Namespace).
			Get(h.ctx, h.app.AppName, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		labelSelector = metav1.FormatLabelSelector(sts.Spec.Selector)
	}
	pods, err := h.client.KubeClient.Kubernetes().CoreV1().Pods(h.app.Namespace).
		List(h.ctx, metav1.ListOptions{LabelSelector: labelSelector})

	if err != nil {
		klog.Errorf("app %s get pods err %v", h.app.AppName, err)
		return nil, err
	}
	return pods, nil
}

func (h *HelmOps) findV1OrClientPods() ([]corev1.Pod, error) {
	podList, err := h.client.KubeClient.Kubernetes().CoreV1().Pods(h.app.Namespace).List(h.ctx, metav1.ListOptions{})
	if err != nil {
		klog.Errorf("app %s get pods err %v", h.app.AppName, err)
		return nil, err
	}
	return livePods(podList.Items), nil

}

func (h *HelmOps) serverNamespaces() []string {
	var out []string
	for _, c := range h.app.SubCharts {
		if !c.Shared {
			continue
		}
		out = append(out, appcfg.ChartNamespace(&c, h.app.OwnerName))
	}
	return out
}

func (h *HelmOps) findServerPods() ([]corev1.Pod, error) {
	pods := make([]corev1.Pod, 0)

	for _, ns := range h.serverNamespaces() {
		podList, err := h.client.KubeClient.Kubernetes().CoreV1().Pods(ns).List(h.ctx, metav1.ListOptions{})
		if err != nil {
			klog.Errorf("app %s get pods err %v", h.app.AppName, err)
			return nil, err
		}
		pods = append(pods, livePods(podList.Items)...)
	}

	return pods, nil
}

// livePods drops pods that are being deleted. Right after a helm
// upgrade the old pods of a Recreate (or rolling) update are still listed
// with their containers marked started; counting them reported an app as
// started before its new pods existed.
func livePods(pods []corev1.Pod) []corev1.Pod {
	out := pods[:0:0]
	for _, p := range pods {
		if p.DeletionTimestamp == nil {
			out = append(out, p)
		}
	}
	return out
}

// workloadsRolledOut reports whether every Deployment and StatefulSet in
// namespaces has picked up its latest spec and has all its replicas on
// it. Until then the pods that exist may all belong to the previous
// revision, so "every pod started" says nothing about the new one.
func (h *HelmOps) workloadsRolledOut(namespaces ...string) (bool, error) {
	kc := h.client.KubeClient.Kubernetes()
	for _, ns := range namespaces {
		deps, err := kc.AppsV1().Deployments(ns).List(h.ctx, metav1.ListOptions{})
		if err != nil {
			return false, err
		}
		stss, err := kc.AppsV1().StatefulSets(ns).List(h.ctx, metav1.ListOptions{})
		if err != nil {
			return false, err
		}
		if !rolledOut(deps.Items, stss.Items) {
			return false, nil
		}
	}
	return true, nil
}

func rolledOut(deps []appsv1.Deployment, stss []appsv1.StatefulSet) bool {
	for _, d := range deps {
		want := int32(1)
		if d.Spec.Replicas != nil {
			want = *d.Spec.Replicas
		}
		if want == 0 || d.DeletionTimestamp != nil || d.Spec.Paused {
			continue
		}
		if d.Status.ObservedGeneration < d.Generation || d.Status.UpdatedReplicas < want {
			return false
		}
	}
	for _, s := range stss {
		want := int32(1)
		if s.Spec.Replicas != nil {
			want = *s.Spec.Replicas
		}
		if want == 0 || s.DeletionTimestamp != nil {
			continue
		}
		// OnDelete and partitioned updates never bring every replica to
		// the new revision on their own; only require the spec be seen.
		if s.Status.ObservedGeneration < s.Generation {
			return false
		}
		if s.Spec.UpdateStrategy.Type == appsv1.OnDeleteStatefulSetStrategyType {
			continue
		}
		if ru := s.Spec.UpdateStrategy.RollingUpdate; ru != nil && ru.Partition != nil && *ru.Partition > 0 {
			continue
		}
		if s.Status.UpdatedReplicas < want {
			return false
		}
	}
	return true
}

func (h *HelmOps) checkIfStartup(pods []corev1.Pod, isServerSide bool) (bool, error) {
	if len(pods) == 0 {
		return false, errors.New("no pod found")
	}
	for _, pod := range pods {
		creationTime := pod.GetCreationTimestamp()
		pendingDuration := time.Since(creationTime.Time)
		pendingKind, err := h.getPendingKind(pod)
		if err != nil {
			return false, err
		}
		if pendingKind == utils.PendingKindInSufficientGPU {
			if isServerSide {
				return false, errors.Join(errcode.ErrServerSidePodPending, errcode.ErrHamiUnschedulable)
			}
			return false, errors.Join(errcode.ErrPodPending, errcode.ErrHamiUnschedulable)
		}

		if err := startupPendingErr(&pod, pendingDuration, isServerSide); err != nil {
			return false, err
		}
	}
	return podhealth.AllPodsStarted(pods), nil
}

// startupPendingErr allows image startup time after placement. An explicit
// scheduling failure can be acted on as soon as its scheduling grace expires.
// A scheduled pod whose containers are still starting — including an init
// container, which keeps the pod Pending for its whole run — is not a
// failure; the install deadline bounds that wait.
func startupPendingErr(pod *corev1.Pod, pendingFor time.Duration, isServerSide bool) error {
	if pod.Status.Phase != corev1.PodPending {
		return nil
	}
	var message string
	if condition := podhealth.UnschedulableCondition(pod); condition != nil {
		if pendingFor < podhealth.SchedulingGrace(condition, 0) {
			return nil
		}
		message = strings.TrimSpace(condition.Message)
	} else {
		// A long scheduling wait should not use up the time to start a
		// container on the node that finally accepted it.
		for _, c := range pod.Status.Conditions {
			if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionTrue &&
				!pod.CreationTimestamp.IsZero() && c.LastTransitionTime.After(pod.CreationTimestamp.Time) {
				pendingFor -= c.LastTransitionTime.Sub(pod.CreationTimestamp.Time)
				break
			}
		}
		if pendingFor <= time.Minute || podStartingNormally(pod) {
			return nil
		}
		message = containerWaitingSummary(pod)
	}
	err := errcode.ErrPodPending
	if isServerSide {
		err = errcode.ErrServerSidePodPending
	}
	if message != "" {
		return fmt.Errorf("%w: %s", err, message)
	}
	return err
}

// podStartingNormally reports a scheduled pod that is still coming up.
// Init containers leave the pod Pending until they finish, and that is
// ordinary startup rather than a scheduling failure. A hard waiting
// reason (ImagePullBackOff, CrashLoopBackOff, ...) is not normal startup.
func podStartingNormally(pod *corev1.Pod) bool {
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	if len(statuses) == 0 {
		return false
	}
	for _, cs := range statuses {
		waiting := cs.State.Waiting
		if waiting == nil {
			continue
		}
		if waiting.Reason != "" && waiting.Reason != "ContainerCreating" && waiting.Reason != "PodInitializing" {
			return false
		}
	}
	return true
}

// containerWaitingSummary says why a scheduled pod is still Pending: the
// first container (init containers first) waiting for a reason other
// than plain creation, e.g. "container web: ImagePullBackOff (Back-off
// pulling image ...)". Empty when there is nothing more specific.
func containerWaitingSummary(pod *corev1.Pod) string {
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		w := cs.State.Waiting
		if w == nil || w.Reason == "" || w.Reason == "ContainerCreating" || w.Reason == "PodInitializing" {
			continue
		}
		if msg := strings.TrimSpace(w.Message); msg != "" {
			return fmt.Sprintf("container %s: %s (%s)", cs.Name, w.Reason, msg)
		}
		return fmt.Sprintf("container %s: %s", cs.Name, w.Reason)
	}
	return ""
}

func (h *HelmOps) getPendingKind(pod corev1.Pod) (string, error) {
	events, err := h.podEvents(pod)
	if err != nil {
		return "", err
	}
	for _, event := range events {
		if event.Reason == utils.PendingKindInSufficientGPU {
			return utils.PendingKindInSufficientGPU, nil
		}
	}
	return "", nil
}

type applicationSettingsSubPolicy struct {
	URI      string `json:"uri"`
	Policy   string `json:"policy"`
	OneTime  bool   `json:"one_time"`
	Duration int32  `json:"valid_duration"`
}

type applicationSettingsPolicy struct {
	DefaultPolicy string                          `json:"default_policy"`
	SubPolicies   []*applicationSettingsSubPolicy `json:"sub_policies"`
	OneTime       bool                            `json:"one_time"`
	Duration      int32                           `json:"valid_duration"`
}

func getApplicationPolicy(policies []appcfg.AppPolicy, entrances []appv1alpha1.Entrance) (string, error) {
	subPolicy := make(map[string][]*applicationSettingsSubPolicy)

	for _, p := range policies {
		subPolicy[p.EntranceName] = append(subPolicy[p.EntranceName],
			&applicationSettingsSubPolicy{
				URI:      p.URIRegex,
				Policy:   p.Level,
				OneTime:  p.OneTime,
				Duration: int32(p.Duration / time.Second),
			})
	}

	policy := make(map[string]applicationSettingsPolicy)
	for _, e := range entrances {
		defaultPolicy := "system"
		sp := subPolicy[e.Name]
		if e.AuthLevel == constants.AuthorizationLevelOfPublic {
			defaultPolicy = constants.AuthorizationLevelOfPublic
		}
		policy[e.Name] = applicationSettingsPolicy{
			DefaultPolicy: defaultPolicy,
			OneTime:       false,
			Duration:      0,
			SubPolicies:   sp,
		}
	}

	policyStr, err := json.Marshal(policy)
	if err != nil {
		return "", err
	}
	return string(policyStr), nil
}

func ParseAppPermission(data []appcfg.AppPermission) []appcfg.AppPermission {
	permissions := make([]appcfg.AppPermission, 0)
	for _, p := range data {
		switch perm := p.(type) {
		case string:
			if perm == "appdata-perm" {
				permissions = append(permissions, appcfg.AppDataRW)
			}
			if perm == "appcache-perm" {
				permissions = append(permissions, appcfg.AppCacheRW)
			}
			if perm == "userdata-perm" {
				permissions = append(permissions, appcfg.UserDataRW)
			}
			if perm == "appCommon-perm" {
				permissions = append(permissions, appcfg.AppCommonRW)
			}
			if perm == "external-perm" {
				permissions = append(permissions, appcfg.ExternalDataRW)
			}

		case appcfg.AppDataPermission:
			permissions = append(permissions, appcfg.AppDataRW)
		case appcfg.AppCachePermission:
			permissions = append(permissions, appcfg.AppCacheRW)
		case appcfg.UserDataPermission:
			permissions = append(permissions, appcfg.UserDataRW)
		case appcfg.AppCommonPermission:
			permissions = append(permissions, appcfg.AppCommonRW)
		case appcfg.ExternalDataPermission:
			permissions = append(permissions, appcfg.ExternalDataRW)
		case []appcfg.ProviderPermission:
			permissions = append(permissions, p)
		case []interface{}:
			var sps []appcfg.ProviderPermission
			for _, item := range perm {
				if m, ok := item.(map[string]interface{}); ok {
					var sp appcfg.ProviderPermission
					if appName, ok := m["appName"].(string); ok {
						sp.AppName = appName
					}
					if providerName, ok := m["providerName"].(string); ok {
						sp.ProviderName = providerName
					}
					if ns, ok := m["namespace"].(string); ok {
						sp.Namespace = ns
					}
					sps = append(sps, sp)
				}
			}
			permissions = append(permissions, sps)
		}
	}
	return permissions
}

func (h *HelmOps) Install() error {
	var err error
	values, err := h.SetValues(true)
	if err != nil {
		klog.Errorf("set values err %v", err)
		return err
	}

	err = h.TaprApply(values, "")
	if err != nil {
		return err
	}

	if err = h.EnsureOlaresCLICredential(); err != nil {
		klog.Errorf("Failed to provision olares-cli credential err=%v", err)
		return err
	}

	err = h.install(values)
	if err != nil && !errors.Is(err, driver.ErrReleaseExists) {
		klog.Errorf("Failed to install chart err=%v", err)
		h.Uninstall()
		return err
	}

	err = h.AddApplicationLabelsToDeployment()
	if err != nil {
		h.Uninstall()
		return err
	}

	isDepClusterScopedApp := false
	client, err := versioned.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	apps, err := client.AppV1alpha1().Applications().List(h.ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}

	for _, dep := range h.app.Dependencies {
		if dep.Type == constants.DependencyTypeSystem {
			continue
		}
		for _, app := range apps.Items {
			if app.Spec.Name == dep.Name && app.Spec.Settings["clusterScoped"] == "true" {
				isDepClusterScopedApp = true
				break
			}
		}

	}
	if isDepClusterScopedApp {
		err = h.AddLabelToNamespaceForDependClusterApp()
		if err != nil {
			h.Uninstall()
			return err
		}
	}

	if err = h.RegisterOrUnregisterAppProvider(Register); err != nil {
		klog.Errorf("Failed to register app provider err=%v", err)
		h.Uninstall()
		return err
	}

	if h.app.Type == appv1alpha1.Middleware.String() {
		return nil
	}

	return nil
}

func (h *HelmOps) WaitForLaunch() (bool, error) {
	if h.options.Source == constants.StudioSource {
		return true, nil
	}

	timer := time.NewTicker(1 * time.Second)
	entrances := h.app.Entrances
	entranceCount := 0
	for _, e := range entrances {
		if !e.Skip {
			entranceCount++
		}
	}
	// health fast-fails the launch on the same conditions WaitForStartUp guards
	// against. Passing WaitForStartUp only proves the containers reported
	// Started once; a pod that afterwards falls into CrashLoopBackOff (or is
	// replaced by one that cannot pull its image) never opens its entrance, and
	// without this the wait would spin until the 60m initializing TTL. Middleware
	// installs skip WaitForStartUp entirely, so this is their only pod-health
	// gate.
	var health podhealth.GraceTracker
	for {
		select {
		case <-timer.C:
			count := 0
			for _, e := range entrances {
				if e.Skip {
					continue
				}
				klog.Info("Waiting service for launch :", e.Host)
				host := fmt.Sprintf("%s.%s", e.Host, h.app.Namespace)
				if apputils.TryConnect(host, strconv.Itoa(int(e.Port))) {
					count++
				}
			}
			if entranceCount == count {
				return true, nil
			}

			if in, ok := h.podHealthInput(); ok {
				sig, fatal, started := health.Observe(podhealth.Run(in))
				if fatal {
					return false, fmt.Errorf("app %s failed to launch: %s", h.app.AppName, sig.Message)
				}
				if started {
					klog.Warningf("app %s pod-health signal (%s: %s); will fail launch if it persists for %s",
						h.app.AppName, sig.Reason, sig.Message, sig.Grace)
				}
			}

		case <-h.ctx.Done():
			klog.Infof("Waiting for launch canceled appName=%s", h.app.AppName)
			return false, h.ctx.Err()
		}
	}
}

// podHealthInput lists the pods in the app namespace and returns a
// podhealth.Input wired with a clientset-backed event fetcher for the
// mount-failure checker. ok is false (and the caller skips this tick's health
// check) when listing fails, so a transient API error neither trips a false
// positive nor resets an in-flight grace window.
func (h *HelmOps) podHealthInput() (podhealth.Input, bool) {
	pods, err := h.client.KubeClient.Kubernetes().CoreV1().Pods(h.app.Namespace).List(h.ctx, metav1.ListOptions{})
	if err != nil {
		klog.Warningf("list pods in namespace %s failed, skip pod-health check: %v", h.app.Namespace, err)
		return podhealth.Input{}, false
	}
	return podhealth.Input{
		Pods:        pods.Items,
		FetchEvents: h.podEvents,
	}, true
}

func (h *HelmOps) podEvents(pod corev1.Pod) ([]corev1.Event, error) {
	selector := fields.OneTermEqualSelector(utils.EventInvolvedObjectUIDField, string(pod.UID))
	events, err := h.client.KubeClient.Kubernetes().CoreV1().Events(pod.Namespace).
		List(h.ctx, metav1.ListOptions{FieldSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	return events.Items, nil
}

func (h *HelmOps) App() *appcfg.ApplicationConfig {
	return h.app
}

func (h *HelmOps) KubeConfig() *rest.Config {
	return h.kubeConfig
}

func (h *HelmOps) ActionConfig() *action.Configuration {
	return h.actionConfig
}

func (h *HelmOps) Settings() *cli.EnvSettings {
	return h.settings
}

func (h *HelmOps) Context() context.Context {
	return h.ctx
}

func (h *HelmOps) Token() string {
	return h.token
}

func (h *HelmOps) Client() *clientset.ClientSet {
	return h.client
}

func (h *HelmOps) Options() *Opt {
	return &h.options
}

func (h *HelmOps) RegisterOrUnregisterAppProvider(operation ProviderOperation) error {
	var providers []*appcfg.ProviderCfg
	appEntrances, err := h.app.GetEntrances(h.ctx)
	if err != nil {
		klog.Errorf("Failed to get app entrances for app %s: %v", h.app.AppName, err)
		return err
	}
	for _, provider := range h.app.Provider {
		providerEntrance, ok := appEntrances[provider.Entrance]
		if !ok {
			err = fmt.Errorf("entrance %s not found for the provider of app %s", provider.Entrance, h.app.AppName)
			klog.Error(err)
			return err
		}

		domain := providerEntrance.URL
		service := fmt.Sprintf("%s.%s:%d", providerEntrance.Host, h.app.Namespace, providerEntrance.Port)

		providers = append(providers, &appcfg.ProviderCfg{
			Service:  service,
			Domain:   domain,
			Provider: provider,
		})
	}

	if len(providers) > 0 {
		register := appcfg.ProviderRegisterRequest{
			AppName:      h.app.AppName,
			AppNamespace: h.app.Namespace,
			Providers:    providers,
		}

		url := fmt.Sprintf("http://%s/provider/v2alpha1/%s", h.systemServerHost(), operation)
		client := resty.New()

		resp, err := client.SetTimeout(2*time.Second).R().
			SetHeader(restful.HEADER_ContentType, restful.MIME_JSON).
			SetAuthToken(h.token).
			SetBody(register).Post(url)
		if err != nil {
			return err
		}

		if resp.StatusCode() != 200 {
			dump, e := httputil.DumpRequest(resp.Request.RawRequest, true)
			if e == nil {
				klog.Errorf("Failed to get response body=%s url=%s", string(dump), url)
			}

			return errors.New(string(resp.Body()))
		}
	}
	return nil
}
