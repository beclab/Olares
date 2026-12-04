package userspace

import (
	"context"
	"crypto"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/beclab/Olares/framework/app-service/pkg/helm"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
)

type Creator struct {
	Deleter
	rand *rand.Rand
}

const (
	USER_SPACE_ROLE = "admin"
	MAX_RAND_INT    = 1000000
	OlaresRootPath  = "OLARES_SYSTEM_ROOT_PATH"
	DefaultRootPath = "/olares"
)

var (
	REQUIRE_PERMISSION_APPS = []string{
		// "files",
		"portfolio",
		"vault",
		"desktop",
		"message",
		"rss",
		"search",
	}
)

func init() {
	envRPA := os.Getenv("REQUIRE_PERMISSION_APPS")
	if envRPA != "" {
		apps := strings.Split(envRPA, ",")
		REQUIRE_PERMISSION_APPS = apps
	}
}

func NewCreator(client client.Client, config *rest.Config, user string) *Creator {
	return &Creator{
		Deleter: Deleter{
			Client:    client,
			k8sConfig: config,
			user:      user,
		},
		rand: rand.New(rand.NewSource(time.Now().Unix())),
	}
}

func (c *Creator) CreateUserApps(ctx context.Context) (int32, int32, error) {
	//userspace, userspaceRoleBinding, err := c.createNamespace(ctx)
	userspaceNs := fmt.Sprintf("user-space-%s", c.user)
	//err := c.createNamespace(ctx)
	//if err != nil {
	//	klog.Errorf("failed to create namespace %s", userspaceNs)
	//	return 0, 0, err
	//}

	//if err != nil {
	//	return 0, 0, err
	//}
	//clear = true

	//defer func() {
	//	if clear {
	//		klog.Infof("Start clear process err=%v", err)
	//		if userspace != "" {
	//			// clear context should not be canceled
	//			clearCtx := context.Background()
	//			if launcherReleaseName != "" {
	//				klog.Warningf("Clear launcher failed launcherReleaseName=%s", launcherReleaseName)
	//
	//				err1 := c.clearLauncher(clearCtx, launcherReleaseName, userspace)
	//				if err1 != nil {
	//					klog.Warningf("Clear launcher failed err=%v", err1)
	//				}
	//			}
	//
	//			klog.Warningf("Clear userspace failed userspace=%s", userspace)
	//
	//			err1 := c.deleteNamespace(clearCtx, userspace, userspaceRoleBinding)
	//			if err1 != nil {
	//				klog.Warningf("Failed to delete namespace err=%v", err1)
	//			}
	//		}
	//	}
	//
	//}()

	chartRoot, err := userspace.UserChartRoot()
	if err != nil {
		return 0, 0, err
	}
	actionCfg, settings, err := helm.InitConfig(c.k8sConfig, userspaceNs)
	if err != nil {
		return 0, 0, err
	}
	c.helmCfg.ActionCfg = actionCfg
	c.helmCfg.Settings = settings

	_, err = c.installLauncher(ctx, userspaceNs, chartRoot)
	if err != nil {
		klog.Errorf("failed to install launcher in ns %s, %v", userspaceNs, err)
		return 0, 0, err
	}
	if err := c.waitForAppServiceAppList(ctx); err != nil {
		return 0, 0, err
	}

	var bfl *corev1.Pod
	if bfl, err = c.checkLauncher(ctx, userspaceNs, checkLauncherRunning); err != nil {
		klog.Errorf("check launcher failed %v", err)
		return 0, 0, err
	}
	klog.Infof("c.name: %s", c.user)
	klog.Infof("userspaceNs: %s", userspaceNs)

	klog.Infof("bflname: %s,namespace: %s", bfl.Name, bfl.Namespace)
	err = c.installSysApps(ctx, bfl, chartRoot)
	if err != nil {
		klog.Errorf("failed to install sys apps %v", err)
		return 0, 0, err
	}

	if _, err := os.Stat(filepath.Join(chartRoot, "apps", "systemserver", "templates", "activation-mesh.yaml")); err == nil {
		if err := helm.WaitForTenantActivationPolicies(ctx, c.k8sConfig, userspaceNs); err != nil {
			return 0, 0, err
		}
	} else if !os.IsNotExist(err) {
		return 0, 0, err
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		return c.wizardReady(ctx, userspaceNs)
	})
	if err != nil {
		return 0, 0, fmt.Errorf("waiting for a ready wizard in %s: %w", userspaceNs, err)
	}
	if err := c.waitForActivationMesh(ctx); err != nil {
		return 0, 0, err
	}
	return 0, 0, nil
}

func (c *Creator) createNamespace(ctx context.Context) error {

	// ns and rolebinding creation moves to bfl

	// create namespace user-space-<user>
	userspaceNs := fmt.Sprintf("user-space-%s", c.user)
	userSystemNs := fmt.Sprintf("user-system-%s", c.user)

	// create user-space namespace
	ns := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: userspaceNs,
			// TODO:hys
			Annotations: map[string]string{
				"kubesphere.io/creator": "",
			},
			Finalizers: []string{
				"finalizers.kubesphere.io/namespaces",
			},
		},
	}
	err := c.Create(ctx, &ns)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		klog.Errorf("failed to create user-space namespace %v", err)
		return err
	}

	// create user-system namespace
	userSystemNamespace := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: userSystemNs,
			Annotations: map[string]string{
				"kubesphere.io/creator": "",
			},
			Finalizers: []string{
				"finalizers.kubesphere.io/namespaces",
			},
		},
	}
	err = c.Create(ctx, &userSystemNamespace)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		klog.Errorf("failed to create user-system namespace %v", err)
		return err
	}
	return nil
}

func (c *Creator) installSysApps(ctx context.Context, bflPod *corev1.Pod, chartRoot string) error {
	vals := make(map[string]interface{})

	vals["bfl"] = map[string]interface{}{
		"username": c.user,
		"nodeName": bflPod.Spec.NodeName,
	}

	vals["global"] = map[string]interface{}{
		"bfl": map[string]string{
			"username": c.user,
		},
	}
	rootPath := DefaultRootPath
	if os.Getenv(OlaresRootPath) != "" {
		rootPath = os.Getenv(OlaresRootPath)
	}
	vals["rootPath"] = rootPath

	pvcData, err := c.findPVC(ctx, bflPod.Namespace)
	if err != nil {
		return err
	}

	var pv corev1.PersistentVolume
	err = c.Get(ctx, types.NamespacedName{Name: pvcData.userspacePv}, &pv)
	if err != nil {
		klog.Errorf("failed to get pv %v", err)
		return err
	}

	// pvc to mount with filebrowser
	pvPath := pv.Spec.HostPath.Path
	vals["pvc"] = map[string]interface{}{
		"userspace": pvcData.userspacePvc,
	}

	vals["userspace"] = map[string]interface{}{
		"appCache": pvcData.appCacheHostPath,
		"userData": fmt.Sprintf("%s/Home", pvPath),
		"appData":  fmt.Sprintf("%s/Data", pvPath),
		"dbdata":   pvcData.dbdataHostPath,
	}

	// generate app key and secret of permission required apps
	osVals := make(map[string]interface{})
	for _, r := range REQUIRE_PERMISSION_APPS {
		k, s := c.genAppkeyAndSecret(r)
		osVals[r] = map[string]interface{}{
			"appKey":    k,
			"appSecret": s,
		}
	}
	if appstoreVal, exists := osVals["appstore"]; exists {
		if appstoreMap, ok := appstoreVal.(map[string]interface{}); ok {
			appstoreMap["marketProvider"] = os.Getenv("MARKET_PROVIDER")
		}
	} else {
		osVals["appstore"] = map[string]interface{}{
			"marketProvider": os.Getenv("MARKET_PROVIDER"),
		}
	}
	vals["os"] = osVals

	var arch string
	var nodes corev1.NodeList

	err = c.List(ctx, &nodes)
	if err != nil {
		return err
	}
	for _, node := range nodes.Items {
		arch = node.Labels["kubernetes.io/arch"]
		break
	}
	vals["cluster"] = map[string]interface{}{
		"arch": arch,
	}

	vals["gpu"] = utils.CPUType // unused currently

	userIndex, userSubnet, err := c.getUserSubnet(ctx)
	if err != nil {
		return err
	}
	vals["tailscaleUserIndex"] = userIndex
	vals["tailscaleUserSubnet"] = userSubnet

	appsDir := filepath.Join(chartRoot, "apps")
	sysApps, err := userspace.GetAppsFromDirectory(appsDir)
	if err != nil {
		return err
	}
	for _, appname := range sysApps {
		name := helm.ReleaseName(appname, c.user)
		_, err = c.helmCfg.ActionCfg.Releases.Last(name)
		if err != nil {
			if errors.Is(err, driver.ErrReleaseNotFound) {
				installErr := helm.InstallCharts(ctx, c.helmCfg.ActionCfg, c.helmCfg.Settings,
					name, filepath.Join(appsDir, appname), "", bflPod.Namespace, vals)
				if installErr != nil && !errors.Is(installErr, driver.ErrReleaseExists) {
					klog.Errorf("failed to install sys app:%s, %v", name, installErr)
					return installErr
				}
			} else {
				klog.Errorf("failed to get last release for %s", name)
				return err
			}
		}

	}
	return nil
}

func (c *Creator) installLauncher(ctx context.Context, userspace, chartRoot string) (string, error) {
	vals := make(map[string]interface{})

	k, s := c.genAppkeyAndSecret("bfl")
	bflValues := map[string]interface{}{
		"username":  c.user,
		"appKey":    k,
		"appSecret": s,
	}
	vals["bfl"] = bflValues
	rootPath := DefaultRootPath
	if os.Getenv(OlaresRootPath) != "" {
		rootPath = os.Getenv(OlaresRootPath)
	}
	vals["rootPath"] = rootPath
	name := helm.ReleaseName("launcher", c.user)
	chartPath := filepath.Join(chartRoot, "launcher")
	chart, err := loader.Load(chartPath)
	if err != nil {
		return "", fmt.Errorf("load launcher: %w", err)
	}
	cfg, settings := c.helmCfg.ActionCfg, c.helmCfg.Settings
	if err := helm.RecoverLauncherUpgrade(ctx, cfg, name); err != nil {
		return "", err
	}
	last, err := cfg.Releases.Last(name)
	if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
		return "", fmt.Errorf("read release %s: %w", name, err)
	}
	for _, dep := range chart.Metadata.Dependencies {
		if dep.Name != fm.LauncherEnrollmentChart {
			continue
		}
		if err := action.CheckDependencies(chart, chart.Metadata.Dependencies); err != nil {
			return "", err
		}
		var previousChart string
		if last != nil {
			if last.Chart == nil || last.Chart.Name() == "" {
				return "", fmt.Errorf("launcher release %s is missing chart metadata", name)
			}
			previousChart = last.Chart.Name()
			// A resumed tenant must retain its originally issued credentials and overrides.
			vals = chartutil.MergeTables(last.Config, vals)
		}
		err := fm.InstallLauncher(previousChart, func() error {
			enrollment := filepath.Join(chartPath, "charts", fm.LauncherEnrollmentChart)
			if last == nil {
				return helm.InstallCharts(ctx, cfg, settings, name, enrollment, "", userspace, nil)
			}
			return helm.UpgradeCharts(ctx, cfg, settings, name, enrollment, "", userspace, nil, helm.NoReuseValues)
		}, func() error {
			return helm.WaitForLauncherPolicies(ctx, c.k8sConfig, userspace, true)
		}, func() error {
			return helm.StartEnrolledLauncher(ctx, cfg, settings, name, chartPath, userspace, vals)
		})
		return name, err
	}
	// Keep the provisioning contract of older tenant bundles.
	staged := chart.Metadata.Annotations["traffic.olares.io/staged-bfl-api-mesh"] == "true"
	var enforced bool
	flags := map[string]interface{}{"prepareAPIMesh": true}
	meshValues := map[string]interface{}{"bfl": flags}
	if last == nil {
		if staged {
			bflValues["prepareAPIMesh"] = true
		}
		if err := helm.InstallCharts(ctx, cfg, settings, name, chartPath, "", userspace, vals); err != nil {
			return "", fmt.Errorf("install launcher: %w", err)
		}
	} else if staged {
		deployed, err := cfg.Releases.Deployed(name)
		if errors.Is(err, driver.ErrNoDeployedReleases) && last.Info.Status == release.StatusFailed {
			deployed, err = last, nil
		}
		if err != nil {
			return "", fmt.Errorf("read deployed launcher: %w", err)
		}
		previous, _ := deployed.Config["bfl"].(map[string]interface{})
		enforced = previous["enforceAPIMesh"] == true
		flags["enforceAPIMesh"] = enforced
		if err := helm.UpgradeLauncher(ctx, cfg, settings, name, chartPath, userspace, meshValues, enforced); err != nil {
			return "", fmt.Errorf("prepare BFL API policies: %w", err)
		}
	}
	if staged {
		tenantAPI := chart.Metadata.Annotations["traffic.olares.io/app-service-tenant-api-mesh"] == "true"
		if err := helm.WaitForLauncherPolicies(ctx, c.k8sConfig, userspace, tenantAPI); err != nil {
			return "", err
		}
		if !enforced {
			flags["enforceAPIMesh"] = true
			if err := helm.UpgradeLauncher(ctx, cfg, settings, name, chartPath, userspace, meshValues, true); err != nil {
				return "", fmt.Errorf("activate BFL API policies: %w", err)
			}
		}
	}
	return name, nil
}

func (c *Creator) findBflAPIPort(ctx context.Context, namespace string) (int32, error) {
	var bflSvc corev1.Service
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: "bfl"}, &bflSvc)
	if err != nil {
		return 0, err
	}

	var port int32 = 0
	for _, p := range bflSvc.Spec.Ports {
		if p.Name == "api" {
			port = p.NodePort
			break
		}
	}

	return port, nil
}

func (c *Creator) getUserSubnet(ctx context.Context) (string, string, error) {
	userIndex, err := kubesphere.GetUserIndexByName(ctx, c.user)
	if err != nil {
		return "0", "", err
	}
	userNum := os.Getenv("OLARES_MAX_USERS")
	if userNum == "" {
		userNum = "1024"
	}
	num, err := strconv.ParseInt(userNum, 10, 64)
	if err != nil {
		return "0", "", err
	}
	userSubnet := utils.SubnetSplit(int(num))[userIndex]
	if userSubnet == nil || userSubnet.String() == "" {
		return "0", "", errors.New("empty userSubnet")
	}
	return userIndex, userSubnet.String(), nil
}

func (c *Creator) wizardReady(ctx context.Context, namespace string) (bool, error) {
	var pods corev1.PodList
	if err := c.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels{"app": "wizard"}); err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase != corev1.PodRunning {
			continue
		}
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				return true, nil
			}
		}
	}
	return false, nil
}

func (c *Creator) genAppkeyAndSecret(app string) (string, string) {
	key := fmt.Sprintf("bytetrade_%s_%d", app, c.rand.Intn(MAX_RAND_INT))
	secret := md5(fmt.Sprintf("%s|%d", key, time.Now().Unix()))

	return key, secret[:16]
}

func md5(str string) string {
	h := crypto.MD5.New()
	h.Write([]byte(str))
	return hex.EncodeToString(h.Sum(nil))
}
