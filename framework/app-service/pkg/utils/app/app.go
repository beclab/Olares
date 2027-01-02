package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"dario.cat/mergo"
	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/applifecycle/domain"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/kubesphere"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	appclient "github.com/beclab/api/pkg/generated/clientset/versioned/typed/app.bytetrade.io/v1alpha1"
	"github.com/beclab/oac"
	"github.com/go-viper/mapstructure/v2"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/repo"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const expectedTokenItems = 2

var (
	ErrInvalidAction     = errors.New("invalid action")
	ErrInvalidPortFormat = errors.New("invalid port format")
)
var protectedNamespace = []string{
	"default",
	"kube-node-lease",
	"kube-public",
	"kube-system",
	"kubekey-system",
	"kubesphere-controls-system",
	"kubesphere-monitoring-federated",
	"kubesphere-monitoring-system",
	"kubesphere-system",
	"user-space-",
	"user-system-",
	"os-platform",
	"os-framework",
	"os-network",
	"os-protected",
	"os-gpu",
	"os-mesh",
	"os-frontend",
}

var forbidNamespace = []string{
	"default",
	"kube-node-lease",
	"kube-public",
	"kube-system",
	"kubekey-system",
	"kubesphere-controls-system",
	"kubesphere-monitoring-federated",
	"kubesphere-monitoring-system",
	"kubesphere-system",
}

var ErrAppNotFoundInChartRepo = errors.New("app not found in chart repo")
var ErrProviderNotFound = errors.New("provider not found")

// UpdateAppState update application status state.
func UpdateAppState(ctx context.Context, am *v1alpha1.ApplicationManager, state string) error {
	client, err := utils.GetClient()
	if err != nil {
		return err
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		app, err := client.AppV1alpha1().Applications().Get(ctx, am.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				// dev mode, try to find app in user-space
				apps, err := client.AppV1alpha1().Applications().List(ctx, metav1.ListOptions{})
				if err != nil {
					return err
				}

				for _, a := range apps.Items {
					if a.Spec.Name == am.Spec.AppName &&
						a.Spec.Owner == am.Spec.AppOwner &&
						a.Spec.Namespace == "user-space-"+a.Spec.Owner {
						app = &a

						break
					}
				}

			} else {
				return err
			}
		}
		now := metav1.Now()
		appCopy := app.DeepCopy()
		appCopy.Status.State = state
		appCopy.Status.StatusTime = &now
		appCopy.Status.UpdateTime = &now

		// set startedTime when app first become running
		if state == v1alpha1.AppRunning.String() && appCopy.Status.StartedTime.IsZero() {
			appCopy.Status.StartedTime = &now
			entranceStatues := make([]v1alpha1.EntranceStatus, 0, len(app.Spec.Entrances))
			for _, e := range app.Spec.Entrances {
				entranceStatues = append(entranceStatues, v1alpha1.EntranceStatus{
					Name:       e.Name,
					State:      v1alpha1.EntranceRunning,
					StatusTime: &now,
					Reason:     v1alpha1.EntranceRunning.String(),
				})
			}
			appCopy.Status.EntranceStatuses = entranceStatues
		}

		if appCopy.Name == "" {
			return nil
		}

		_, err = client.AppV1alpha1().Applications().Get(ctx, appCopy.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}

		_, err = client.AppV1alpha1().Applications().UpdateStatus(ctx, appCopy, metav1.UpdateOptions{})

		return err
	})

}

// StateTransitionGuard, if non-nil, is consulted by UpdateAppMgrStatus to
// decide whether a (currentState -> requestedState) transition is allowed.
// Returning false rejects the patch.
//
// It is injected at init time by the pkg/appstate package (which owns the
// authoritative transition table). The indirection breaks an import cycle:
// pkg/appstate already imports pkg/utils/app, so pkg/utils/app cannot import
// pkg/appstate directly. When the guard is nil (e.g. in unit tests that do
// not link pkg/appstate) the legacy behaviour is preserved — any transition
// is accepted.
var StateTransitionGuard func(from, to v1alpha1.ApplicationManagerState) bool

// UpdateAppMgrStatus update applicationmanager status, if filed in parameter status is empty that field will not be set.
func UpdateAppMgrStatus(name string, status v1alpha1.ApplicationManagerStatus, modifiers ...func(*v1alpha1.ApplicationManager)) (*v1alpha1.ApplicationManager, error) {
	client, err := utils.GetClient()
	if err != nil {
		return nil, err
	}
	var appMgr *v1alpha1.ApplicationManager

	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		appMgr, err = client.AppV1alpha1().ApplicationManagers().Get(context.TODO(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		appMgrCopy := appMgr.DeepCopy()

		status.OpGeneration = appMgrCopy.Status.OpGeneration + 1
		status.OpRecords = appMgrCopy.Status.OpRecords

		if status.State == "" {
			status.State = appMgrCopy.Status.State
		}
		if status.Message == "" {
			status.Message = appMgrCopy.Status.Message
		}
		if status.Reason == "" {
			status.Reason = appMgrCopy.Status.Reason
		}
		payload := status.Payload
		if payload == nil {
			payload = make(map[string]string)
		}
		for k, v := range appMgrCopy.Status.Payload {
			if _, ok := payload[k]; !ok {
				payload[k] = v
			}
		}
		status.Payload = payload

		// Reject undeclared transitions if a guard has been wired in.
		// The check runs INSIDE the retry loop so it sees the latest
		// persisted state, matching pkg/appstate's updateStatus
		// invariant: if the state was changed underneath us between
		// Get and Update, the next attempt's check is against the
		// fresh state, not a stale snapshot.
		if guard := StateTransitionGuard; guard != nil && !guard(appMgrCopy.Status.State, status.State) {
			err := fmt.Errorf("invalid state transition for %s: %s -> %s (rejected by guard)",
				name, appMgrCopy.Status.State, status.State)
			klog.Warningf("UpdateAppMgrStatus rejected: %v", err)
			return err
		}

		appMgrCopy.Status = status
		for _, modifier := range modifiers {
			if modifier != nil {
				modifier(appMgrCopy)
			}
		}

		appMgr, err = client.AppV1alpha1().ApplicationManagers().Update(context.TODO(), appMgrCopy, metav1.UpdateOptions{})
		return err
	})

	return appMgr, err
}

// AppEnvPlan holds the values used to render an install before admission writes them.
type AppEnvPlan struct {
	Desired   *sysv1alpha1.AppEnv
	original  *sysv1alpha1.AppEnv
	namespace *corev1.Namespace
}

func PlanAppEnv(ctx context.Context, c client.Reader, appConfig *appcfg.ApplicationConfig) (*AppEnvPlan, error) {
	if appConfig == nil {
		return nil, fmt.Errorf("app config is nil")
	}
	if len(appConfig.Envs) == 0 {
		return &AppEnvPlan{}, nil
	}

	desired := &sysv1alpha1.AppEnv{
		ObjectMeta: metav1.ObjectMeta{
			Name:      FormatAppEnvName(appConfig.AppName, appConfig.OwnerName),
			Namespace: appConfig.Namespace,
		},
		AppName:  appConfig.AppName,
		AppOwner: appConfig.OwnerName,
	}
	for i := range appConfig.Envs {
		env := appConfig.Envs[i].DeepCopy()
		if env.ValueFrom != nil && env.ValueFrom.EnvName == "" {
			env.ValueFrom = nil
		}
		if env.ValueFrom != nil {
			env.Value = ""
			env.Default = ""
			env.Type = ""
			env.Editable = false
			env.Options = nil
			env.RemoteOptions = ""
			env.Regex = ""
			env.ValueFrom.Status = constants.EnvRefStatusPending
		}
		desired.Envs = append(desired.Envs, *env)
	}

	existing := &sysv1alpha1.AppEnv{}
	err := c.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	switch {
	case apierrors.IsNotFound(err):
		existing = nil
	case err != nil:
		return nil, err
	default:
		merged := existing.DeepCopy()
		indices := make(map[string]int, len(merged.Envs))
		for i, env := range merged.Envs {
			indices[env.EnvName] = i
		}
		for _, env := range desired.Envs {
			i, ok := indices[env.EnvName]
			if !ok {
				indices[env.EnvName] = len(merged.Envs)
				merged.Envs = append(merged.Envs, env)
				continue
			}
			if err := mergo.Merge(&merged.Envs[i], env); err != nil {
				return nil, fmt.Errorf("merge app env %s: %w", env.EnvName, err)
			}
			merged.Envs[i].Default = env.Default
		}
		desired = merged
	}
	if _, err := ResolveAppEnvReferences(ctx, c, desired); err != nil {
		return nil, err
	}
	plan := &AppEnvPlan{Desired: desired, original: existing}
	if pin := os.Getenv("TRAFFIC_ENTRY_UID"); pin != "" && existing == nil && mesh.ReleaseNamespace(desired.Namespace) {
		if desired.AppName == "" || desired.AppOwner == "" || desired.Namespace != ResolveInstallNamespace(desired.AppName, desired.AppOwner, appConfig) {
			return nil, fmt.Errorf("invalid application namespace %s", desired.Namespace)
		}
		if !appConfig.IsShared() {
			pin = ""
		}
		plan.namespace = mesh.NewReleaseNamespace(desired.Namespace, desired.AppName, desired.AppOwner, pin)
	}
	return plan, nil
}

// Digest identifies the environment inputs approved for the pending upgrade.
func (p *AppEnvPlan) Digest() (string, error) {
	var envs []sysv1alpha1.AppEnvVar
	if p.Desired != nil {
		envs = p.Desired.Envs
	}
	data, err := json.Marshal(envs)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (p *AppEnvPlan) Apply(ctx context.Context, c client.Client) error {
	if p.Desired == nil {
		return nil
	}
	if p.original == nil {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: p.Desired.Namespace}}
		if p.namespace != nil {
			ns = p.namespace.DeepCopy()
		}
		if err := c.Create(ctx, ns); err != nil {
			if !apierrors.IsAlreadyExists(err) {
				return err
			}
			if p.namespace != nil {
				var live corev1.Namespace
				if err := c.Get(ctx, client.ObjectKey{Name: ns.Name}, &live); err != nil {
					return err
				}
				if live.DeletionTimestamp != nil || !MatchesAppNamespace(&live, p.Desired.AppName, p.Desired.AppOwner, false) {
					return fmt.Errorf("application namespace identity conflict in %s", ns.Name)
				}
			}
		}
		return c.Create(ctx, p.Desired)
	}
	// Even an otherwise empty patch must check the version used for rendering.
	// A concurrent value edit can change the chart's memory or GPU request.
	return c.Patch(ctx, p.Desired, client.MergeFromWithOptions(p.original, client.MergeFromWithOptimisticLock{}))
}

// Restore reverses an applied plan if its exact revision is still current.
func (p *AppEnvPlan) Restore(ctx context.Context, c client.Client) error {
	if p.Desired == nil {
		return nil
	}
	if p.original == nil {
		return client.IgnoreNotFound(c.Delete(ctx, p.Desired, client.Preconditions{UID: &p.Desired.UID, ResourceVersion: &p.Desired.ResourceVersion}))
	}
	if p.original.NeedApply == p.Desired.NeedApply && reflect.DeepEqual(p.original.Envs, p.Desired.Envs) {
		return nil
	}
	restored := p.Desired.DeepCopy()
	restored.Envs = p.original.Envs
	restored.NeedApply = p.original.NeedApply
	return c.Patch(ctx, restored, client.MergeFromWithOptions(p.Desired, client.MergeFromWithOptimisticLock{}))
}

func ApplyAppEnv(ctx context.Context, c client.Client, appConfig *appcfg.ApplicationConfig) (*sysv1alpha1.AppEnv, error) {
	plan, err := PlanAppEnv(ctx, c, appConfig)
	if err != nil {
		return nil, err
	}
	if err := plan.Apply(ctx, c); err != nil {
		return nil, err
	}
	return plan.Desired, nil
}

// GetDeployedReleaseVersion check whether app has been deployed and return release chart version
func GetDeployedReleaseVersion(actionConfig *action.Configuration, appName string) (string, int, error) {
	client := action.NewGet(actionConfig)
	release, err := client.Run(appName)
	if err != nil {
		return "", 0, err
	}
	return release.Chart.Metadata.Version, release.Version, nil
}

// CreateSysAppMgr create an applicationmanager for the system application.
func CreateSysAppMgr(app, owner string) error {
	client, err := utils.GetClient()
	if err != nil {
		return err
	}
	appNamespace, _ := utils.AppNamespace(app, owner, "user-space")
	now := metav1.Now()
	appMgr := &v1alpha1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{
			Name: fmt.Sprintf("%s-%s", appNamespace, app),
		},
		Spec: v1alpha1.ApplicationManagerSpec{
			OpType:       v1alpha1.InstallOp,
			AppName:      app,
			RawAppName:   app,
			AppNamespace: appNamespace,
			AppOwner:     owner,
			Source:       "system",
			Type:         "app",
		},
	}

	a, err := client.AppV1alpha1().ApplicationManagers().Get(context.TODO(), appMgr.Name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if apierrors.IsNotFound(err) {
		a, err = client.AppV1alpha1().ApplicationManagers().Create(context.TODO(), appMgr, metav1.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}

	appMgrCopy := a.DeepCopy()
	status := v1alpha1.ApplicationManagerStatus{
		OpType:       v1alpha1.InstallOp,
		State:        v1alpha1.Running,
		OpGeneration: int64(0),
		Message:      "sys app install completed",
		UpdateTime:   &now,
		StatusTime:   &now,
	}
	appMgrCopy.Status = status
	_, err = client.AppV1alpha1().ApplicationManagers().Update(context.TODO(), appMgrCopy, metav1.UpdateOptions{})
	return err
}

// GetAppMgrStatus returns status of an applicationmanager.
func GetAppMgrStatus(name string) (*v1alpha1.ApplicationManagerStatus, error) {
	client, err := utils.GetClient()
	if err != nil {
		return nil, err
	}
	appMgr, err := client.AppV1alpha1().ApplicationManagers().Get(context.TODO(), name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}

	return &appMgr.Status, nil
}

// FmtAppMgrName returns applicationmanager name for application.
func FmtAppMgrName(app, owner, ns string) (string, error) {
	namespace, err := utils.AppNamespace(app, owner, ns)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s", namespace, app), nil
}

// SharedAppNamespace returns the deterministic namespace used for a
// shared app. Single source of truth so install handlers, lookups and the
// proxy all agree on the same value.
func SharedAppNamespace(app string) string {
	return fmt.Sprintf("%s-shared", app)
}

// SharedAppMgrName returns the deterministic ApplicationManager name for a
// shared  app: '{app}-shared-{app}', following the same '{ns}-{app}' rule
// FmtAppMgrName uses for v1/v2.
func SharedAppMgrName(app string) string {
	return fmt.Sprintf("%s-%s", SharedAppNamespace(app), app)
}

// ResolveAppMgrName returns the ApplicationManager name for the given app:
//   - if a shared AM exists at SharedAppMgrName(app), return that name and
//     isShared=true.
//   - otherwise fall back to FmtAppMgrName(app, owner, "") and
//     isShared=false. This covers both v1 apps and v3+per-user apps, both
//     of which use the per-user "{app}-{owner}-{app}" name format.
//
// Lifecycle handlers should call this first so any admin can target a shared
// app regardless of who originally installed it. Install does NOT need this
// helper — install creates the AM, it doesn't look it up.
func ResolveAppMgrName(ctx context.Context, app, owner string) (name string, isShared bool, err error) {
	versioned, err := utils.GetClient()
	if err != nil {
		return "", false, err
	}
	sharedName := SharedAppMgrName(app)
	if _, getErr := versioned.AppV1alpha1().ApplicationManagers().Get(ctx, sharedName, metav1.GetOptions{}); getErr == nil {
		return sharedName, true, nil
	} else if !apierrors.IsNotFound(getErr) {
		return "", false, getErr
	}
	name, err = FmtAppMgrName(app, owner, "")
	return name, false, err
}

// TryConnect try to connect to a service with specified host and port.
func TryConnect(host string, port string) bool {
	timeout := time.Second
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), timeout)
	if err != nil {
		// A probe: callers poll until the entrance answers.
		klog.Infof("Try to connect: %s:%s err=%v", host, port, err)
		return false
	}
	if conn != nil {
		defer conn.Close()
		return true
	}

	return false
}

// GetAppID returns appID for an application.
// for system app appID equals name, otherwise appID equals md5(name)[:8].
func GetAppID(name string) string {
	if userspace.IsSysApp(name) {
		return name
	}
	return utils.Md5String(name)[:8]
}

// GetPendingOrRunningTask returns pending and running state applicationmanager.
func GetPendingOrRunningTask(ctx context.Context) (ams []v1alpha1.ApplicationManager, err error) {
	ams = make([]v1alpha1.ApplicationManager, 0)
	client, err := utils.GetClient()
	if err != nil {
		return ams, err
	}
	list, err := client.AppV1alpha1().ApplicationManagers().List(ctx, metav1.ListOptions{})
	if err != nil {
		return ams, err
	}
	for _, am := range list.Items {
		if am.Status.State == v1alpha1.Pending || am.Status.State == v1alpha1.Installing ||
			am.Status.State == v1alpha1.Uninstalling || am.Status.State == v1alpha1.Upgrading ||
			am.Status.State == v1alpha1.UpgradePending || am.Status.State == v1alpha1.UpgradeDownloading {
			ams = append(ams, am)
		}
	}

	return ams, nil
}

// UpdateStatus update application state and applicationmanager state.
func UpdateStatus(appMgr *appcfg.ApplicationManager, state appcfg.ApplicationManagerState,
	opRecord *appcfg.OpRecord, message string) error {
	client, _ := utils.GetClient()
	var err error
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		appMgr, err = client.AppV1alpha1().ApplicationManagers().Get(context.TODO(), appMgr.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		now := metav1.Now()
		appMgrCopy := appMgr.DeepCopy()
		appMgrCopy.Status.State = state
		appMgrCopy.Status.Message = message
		appMgrCopy.Status.StatusTime = &now
		appMgrCopy.Status.UpdateTime = &now
		if opRecord != nil {
			appMgrCopy.Status.OpRecords = append([]v1alpha1.OpRecord{*opRecord}, appMgr.Status.OpRecords...)
		}
		if len(appMgr.Status.OpRecords) > 20 {
			appMgrCopy.Status.OpRecords = appMgr.Status.OpRecords[:20:20]
		}
		//klog.Infof("utils: UpdateStatus: %v", appMgrCopy.Status.Conditions)

		_, err = client.AppV1alpha1().ApplicationManagers().Update(context.TODO(), appMgrCopy, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
		//if len(appState) > 0 {
		//	err = UpdateAppState(context.TODO(), appMgr, appState.String())
		//	if err != nil {
		//		return err
		//	}
		//}
		return err
	})
}

func IsProtectedNamespace(namespace string) bool {
	for _, n := range protectedNamespace {
		if strings.HasPrefix(namespace, n) {
			return true
		}
	}
	return false
}

func IsForbidNamespace(namespace string) bool {
	for _, n := range forbidNamespace {
		if namespace == n {
			return true
		}
	}
	return false
}

// ACLProto If the ACL proto field is empty, it allows ICMPv4, ICMPv6, TCP, and UDP as per Tailscale behaviour
var ACLProto = sets.NewString("", "igmp", "ipv4", "ip-in-ip", "tcp", "egp", "igp", "udp", "gre", "esp", "ah", "sctp", "icmp")

func CheckTailScaleACLs(acls []appcfg.ACL) error {
	if len(acls) == 0 {
		return nil
	}
	var err error
	// fill default value fro ACL
	for i := range acls {
		acls[i].Action = "accept"
		acls[i].Src = []string{"*"}
	}
	for _, acl := range acls {
		err = parseProtocol(acl.Proto)
		if err != nil {
			return err
		}
		for _, dest := range acl.Dst {
			_, _, err = parseDestination(dest)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func parseProtocol(protocol string) error {
	if ACLProto.Has(protocol) {
		return nil
	}
	return fmt.Errorf("unsupported protocol: %v", protocol)
}

// parseDestination from
// https://github.com/juanfont/headscale/blob/770f3dcb9334adac650276dcec90cd980af53c6e/hscontrol/policy/acls.go#L475
func parseDestination(dest string) (string, string, error) {
	var tokens []string

	// Check if there is a IPv4/6:Port combination, IPv6 has more than
	// three ":".
	tokens = strings.Split(dest, ":")
	if len(tokens) < expectedTokenItems || len(tokens) > 3 {
		port := tokens[len(tokens)-1]

		maybeIPv6Str := strings.TrimSuffix(dest, ":"+port)

		filteredMaybeIPv6Str := maybeIPv6Str
		if strings.Contains(maybeIPv6Str, "/") {
			networkParts := strings.Split(maybeIPv6Str, "/")
			filteredMaybeIPv6Str = networkParts[0]
		}

		if maybeIPv6, err := netip.ParseAddr(filteredMaybeIPv6Str); err != nil && !maybeIPv6.Is6() {

			return "", "", fmt.Errorf(
				"failed to parse destination, tokens %v: %w",
				tokens,
				ErrInvalidPortFormat,
			)
		} else {
			tokens = []string{maybeIPv6Str, port}
		}
	}

	var alias string
	// We can have here stuff like:
	// git-server:*
	// 192.168.1.0/24:22
	// fd7a:115c:a1e0::2:22
	// fd7a:115c:a1e0::2/128:22
	// tag:montreal-webserver:80,443
	// tag:api-server:443
	// example-host-1:*
	if len(tokens) == expectedTokenItems {
		alias = tokens[0]
	} else {
		alias = fmt.Sprintf("%s:%s", tokens[0], tokens[1])
	}

	return alias, tokens[len(tokens)-1], nil
}

// ACLDestinationPort returns the port token of a headscale ACL destination.
// "*:443" yields "443". "tag:api-server:80,443" yields "80,443".
func ACLDestinationPort(dest string) (string, error) {
	_, port, err := parseDestination(dest)
	return port, err
}

func TryToGetAppdataDirFromDeployment(ctx context.Context, namespace, name, owner string, appData bool) (appCacheDirs []string, appDataDirs []string, err error) {
	userspaceNs := utils.UserspaceName(owner)
	config, err := ctrl.GetConfig()
	if err != nil {
		return
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return
	}
	sts, err := clientset.AppsV1().StatefulSets(userspaceNs).Get(ctx, "bfl", metav1.GetOptions{})
	if err != nil {
		return
	}
	appCachePath := sts.GetAnnotations()["appcache_hostpath"]
	if len(appCachePath) == 0 {
		err = errors.New("empty appcache_hostpath")
		return
	}
	if !strings.HasSuffix(appCachePath, "/") {
		appCachePath += "/"
	}

	userspacePath := sts.GetAnnotations()["userspace_hostpath"]
	if len(userspacePath) == 0 {
		err = errors.New("empty userspace_hostpath annotation")
		return
	}
	appDataPath := filepath.Join(userspacePath, "Data")
	if !strings.HasSuffix(appDataPath, "/") {
		appDataPath += "/"
	}

	// Host paths often live on a sibling workload. source mounts Data on
	// source-server, while the Deployment named source has no volumes.
	deployments, err := clientset.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	statefulSets, err := clientset.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return
	}
	appCacheDirs, appDataDirs = collectAppHostDirs(deployments.Items, statefulSets.Items, appCachePath, appDataPath, appData)
	klog.Infof("app %s host dirs cache=%v data=%v includeData=%v", name, appCacheDirs, appDataDirs, appData)
	return appCacheDirs, appDataDirs, nil
}

// collectAppHostDirs returns the first path segment under the cache and,
// when includeData is set, Data host roots mounted by any of these workloads.
func collectAppHostDirs(deployments []appsv1.Deployment, statefulSets []appsv1.StatefulSet, cachePath, dataPath string, includeData bool) (cacheDirs, dataDirs []string) {
	cacheSeen := sets.NewString()
	dataSeen := sets.NewString()
	add := func(volumes []corev1.Volume) {
		for _, v := range volumes {
			if dir := hostPathSubdir(v, cachePath); dir != "" && !cacheSeen.Has(dir) {
				cacheSeen.Insert(dir)
				cacheDirs = append(cacheDirs, dir)
			}
			if !includeData {
				continue
			}
			if dir := hostPathSubdir(v, dataPath); dir != "" && !dataSeen.Has(dir) {
				dataSeen.Insert(dir)
				dataDirs = append(dataDirs, dir)
			}
		}
	}
	for i := range deployments {
		add(deployments[i].Spec.Template.Spec.Volumes)
	}
	for i := range statefulSets {
		add(statefulSets[i].Spec.Template.Spec.Volumes)
	}
	return cacheDirs, dataDirs
}

func hostPathSubdir(v corev1.Volume, base string) string {
	if v.HostPath == nil {
		return ""
	}
	return GetFirstSubDir(v.HostPath.Path, base)
}

func GetFirstSubDir(fullPath, basePath string) string {
	if basePath == "" {
		return ""
	}
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}

	if !strings.HasPrefix(fullPath, basePath) {
		return ""
	}

	relPath := strings.TrimPrefix(fullPath, basePath)
	if relPath == "" {
		return ""
	}

	parts := strings.Split(relPath, "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

type ConfigOptions struct {
	App          string
	RepoURL      string
	Owner        string
	Version      string
	Admin        string
	MarketSource string
	IsAdmin      bool
	RawAppName   string
	SelectedGpu  string
	// NeedDownloadChart controls whether GetIndexAndDownloadChart should be
	// invoked to fetch the chart from the repo. When false (the default) and
	// ChartPath is empty, the chart is read from the legacy flat path
	// (appcfg.ChartsPath + "/" + RawAppName) written by earlier releases.
	NeedDownloadChart bool
	// ChartPath is a chart root already on disk, normally the one the first
	// download of this request returned (GetAppConfigVersion) or the
	// ChartsName stored on the ApplicationManager. It takes precedence over
	// both NeedDownloadChart and the legacy flat path.
	ChartPath string
	// ChartURL (relative to RepoURL) and ChartDigest ("sha256:<hex>") name
	// the exact package market rendered. When both are set the download
	// skips static-index.yaml and verifies the package.
	ChartURL    string
	ChartDigest string
	// for v3 app, upload source need to find origin chart
	ChartOwner string
}

// GetAppConfig get app installation configuration from app store
func GetAppConfig(ctx context.Context, options *ConfigOptions) (*appcfg.ApplicationConfig, string, error) {
	if options == nil {
		return nil, "", fmt.Errorf("options parameter is nil")
	}
	if options.RepoURL == "" {
		return nil, "", fmt.Errorf("url info is empty, repo [%s]", options.RepoURL)
	}

	var (
		appcfg    *appcfg.ApplicationConfig
		chartPath string
		err       error
	)

	appcfg, chartPath, err = getAppConfigFromRepo(ctx, options)
	if err != nil {
		return nil, chartPath, err
	}

	appcfg.Namespace = ResolveInstallNamespace(options.App, options.Owner, appcfg)
	if appcfg.IsMiddleware() {
		klog.Infof("appcfg.IsMiddleware, set namespace=%s", appcfg.Namespace)
	}
	// Shared apps are addressed to the cluster owner (the olares "owner"
	// role user) so OwnerName / Application.spec.owner stay stable across
	// admins. This is the canonical write site referenced by the reload
	// path pkg/appcfg.GetAppInstallationConfig. v1/v2 and v3+per-user apps
	// keep the installing user.
	if appcfg.IsShared() {
		clusterOwner, cErr := kubesphere.GetClusterOwner(ctx)
		if cErr != nil {
			return nil, chartPath, cErr
		}
		appcfg.OwnerName = clusterOwner
	} else {
		appcfg.OwnerName = options.Owner
	}
	appcfg.ChartOwner = options.ChartOwner
	appcfg.RepoURL = options.RepoURL
	return appcfg, chartPath, nil
}

func getAppConfigFromRepo(ctx context.Context, options *ConfigOptions) (*appcfg.ApplicationConfig, string, error) {
	var chartPath string
	if options.ChartPath != "" {
		chartPath = options.ChartPath
	} else if options.NeedDownloadChart {
		var err error
		chartPath, err = GetIndexAndDownloadChart(ctx, options)
		if err != nil {
			klog.Errorf("failed to get index and download chart app: %s, rawAppName: %s, %v", options.App, options.RawAppName, err)
			return nil, chartPath, err
		}
	} else {
		chartPath = appcfg.ChartsPath + "/" + options.RawAppName
		klog.Infof("skip GetIndexAndDownloadChart for app=%s rawAppName=%s, using local chartPath=%s", options.App, options.RawAppName, chartPath)
	}
	return getAppConfigFromConfigurationFile(options, chartPath)
}

// GetAppConfigVersion downloads the chart for options and returns its manifest
// API version together with the local chart root. Callers pass that root on
// as ConfigOptions.ChartPath so the rest of the request reads the very chart
// that was downloaded here.
func GetAppConfigVersion(ctx context.Context, options *ConfigOptions) (appcfg.APIVersion, string, error) {
	chartPath, err := GetIndexAndDownloadChart(ctx, options)
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(filepath.Join(chartPath, oac.ManifestFileName))
	if err != nil {
		return "", "", err
	}
	versions, err := oac.PeekManifestVersions(raw)
	if err != nil {
		return "", "", err
	}
	return appcfg.APIVersion(versions.APIVersion), chartPath, nil
}

// parseLegacyAppRequirement parses the scalar spec.required* fields of a
// manifest into an AppRequirement. For legacy manifests (< 0.12.0) it also
// applies any supportedGpu special-resource overrides for the selected GPU
// type so the returned AppRequirement reflects the effective scalar values.
//
// New-format manifests (>= 0.12.0) do not use spec.required* / supportedGpu;
// for them the returned value is just a best-effort scalar fallback that
// ResolveRequirement will replace with the resource-mode-based result.
func parseLegacyAppRequirement(cfg *appcfg.AppConfiguration, selectedGpu string) (appcfg.AppRequirement, error) {
	parseQty := func(s string) (*resource.Quantity, error) {
		if s == "" {
			return nil, nil
		}
		q, err := resource.ParseQuantity(s)
		if err != nil {
			if errors.Is(err, resource.ErrFormatWrong) {
				return nil, nil
			}
			return nil, err
		}
		return &q, nil
	}

	mem, err := parseQty(cfg.Spec.RequiredMemory)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	disk, err := parseQty(cfg.Spec.RequiredDisk)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	cpu, err := parseQty(cfg.Spec.RequiredCPU)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	gpu, err := parseQty(cfg.Spec.RequiredGPU)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	limMem, err := parseQty(cfg.Spec.LimitedMemory)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	limDisk, err := parseQty(cfg.Spec.LimitedDisk)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	limCPU, err := parseQty(cfg.Spec.LimitedCPU)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}
	limGPU, err := parseQty(cfg.Spec.LimitedGPU)
	if err != nil {
		return appcfg.AppRequirement{}, err
	}

	if !oac.IsNewOlaresManifestVersion(cfg.ConfigVersion) {
		// Default supportedGpu list when the manifest leaves it empty.
		if len(cfg.Spec.SupportedGpu) == 0 {
			cfg.Spec.SupportedGpu = []interface{}{utils.NvidiaCardType, utils.GB10ChipType, utils.AMDType, utils.CPUType, utils.MooreSocType, utils.AppleMChipType, utils.IntelType}
		}

		if selectedGpu != "" && gpu != nil && !gpu.IsZero() {
			found := false
			for _, supportedGpu := range cfg.Spec.SupportedGpu {
				if str, ok := supportedGpu.(string); ok && str == selectedGpu {
					found = true
					break
				}
				supportedGpuMap, ok := supportedGpu.(map[string]interface{})
				if !ok {
					continue
				}
				rr, ok := supportedGpuMap[selectedGpu].(map[string]interface{})
				if !ok {
					continue
				}
				found = true

				var sr appcfg.SpecialResource
				if err := mapstructure.Decode(rr, &sr); err != nil {
					return appcfg.AppRequirement{}, fmt.Errorf("failed to decode special resource for selected GPU type %s: %v", selectedGpu, err)
				}
				for _, setter := range []struct {
					dst **resource.Quantity
					src *string
				}{
					{dst: &mem, src: sr.RequiredMemory},
					{dst: &disk, src: sr.RequiredDisk},
					{dst: &cpu, src: sr.RequiredCPU},
					{dst: &gpu, src: sr.RequiredGPU},
					{dst: &limMem, src: sr.LimitedMemory},
					{dst: &limDisk, src: sr.LimitedDisk},
					{dst: &limCPU, src: sr.LimitedCPU},
					{dst: &limGPU, src: sr.LimitedGPU},
				} {
					if setter.src == nil || *setter.src == "" {
						continue
					}
					q, err := parseQty(*setter.src)
					if err != nil {
						return appcfg.AppRequirement{}, fmt.Errorf("failed to parse special resource quantity %s: %v", *setter.src, err)
					}
					*setter.dst = q
				}
				break
			}
			if !found {
				return appcfg.AppRequirement{}, fmt.Errorf("selected GPU type %s is not supported", selectedGpu)
			}
		}
	}

	return appcfg.AppRequirement{
		Memory:        mem,
		CPU:           cpu,
		Disk:          disk,
		GPU:           gpu,
		LimitedMemory: limMem,
		LimitedCPU:    limCPU,
		LimitedDisk:   limDisk,
		LimitedGPU:    limGPU,
	}, nil
}

func toApplicationConfig(opt *ConfigOptions, chart string, cfg *appcfg.AppConfiguration) (*appcfg.ApplicationConfig, string, error) {
	var permission []appcfg.AppPermission
	if cfg.Permission.AppData {
		permission = append(permission, appcfg.AppDataRW)
	}
	if cfg.Permission.AppCache {
		permission = append(permission, appcfg.AppCacheRW)
	}
	if len(cfg.Permission.UserData) > 0 {
		permission = append(permission, appcfg.UserDataRW)
	}

	if cfg.Permission.AppCommon {
		permission = append(permission, appcfg.AppCommonRW)
	}

	if cfg.Permission.ExternalData {
		permission = append(permission, appcfg.ExternalDataRW)
	}

	if len(cfg.Permission.Provider) > 0 {
		var perm []appcfg.ProviderPermission
		for _, s := range cfg.Permission.Provider {
			perm = append(perm, appcfg.ProviderPermission(s))
		}
		permission = append(permission, perm)
	}

	legacyReq, err := parseLegacyAppRequirement(cfg, opt.SelectedGpu)
	if err != nil {
		return nil, chart, err
	}

	// transform from Policy to AppPolicy
	var policies []appcfg.AppPolicy
	for _, p := range cfg.Options.Policies {
		d, _ := time.ParseDuration(p.Duration)
		policies = append(policies, appcfg.AppPolicy{
			EntranceName: p.EntranceName,
			URIRegex:     p.URIRegex,
			Level:        p.Level,
			OneTime:      p.OneTime,
			Duration:     d,
		})
	}

	// check dependencies version format
	for _, dep := range cfg.Options.Dependencies {
		if err = checkVersionFormat(dep.Version); err != nil {
			return nil, chart, err
		}
	}

	if cfg.Middleware != nil && cfg.Middleware.Redis != nil {
		if len(cfg.Middleware.Redis.Namespace) == 0 {
			return nil, chart, errors.New("middleware of Redis namespace can not be empty")
		}
	}
	var appid string
	if userspace.IsSysApp(opt.App) {
		appid = opt.App
	} else {
		appid = utils.Md5String(opt.App)[:8]
	}

	if appcfg.APIVersion(cfg.APIVersion) == appcfg.V2 {
		// V2: additional validation for app config
	}
	podSelectors := make([]metav1.LabelSelector, 0)
	for _, p := range cfg.Permission.Provider {
		podSelectors = append(podSelectors, p.PodSelectors...)
	}

	appConfig := &appcfg.ApplicationConfig{
		AppID:                appid,
		APIVersion:           appcfg.APIVersion(cfg.APIVersion),
		CfgFileVersion:       cfg.ConfigVersion,
		AppName:              opt.App,
		RawAppName:           opt.RawAppName,
		Title:                cfg.Metadata.Title,
		Version:              cfg.Metadata.Version,
		Target:               cfg.Metadata.Target,
		ChartsName:           chart,
		Entrances:            cfg.Entrances,
		Ports:                cfg.Ports,
		TailScale:            cfg.TailScale,
		Icon:                 cfg.Metadata.Icon,
		Permission:           permission,
		Requirement:          legacyReq,
		Policies:             policies,
		Middleware:           cfg.Middleware,
		ResetCookieEnabled:   cfg.Options.ResetCookie.Enabled,
		Dependencies:         cfg.Options.Dependencies,
		Conflicts:            cfg.Options.Conflicts,
		AppScope:             cfg.Options.AppScope,
		WsConfig:             cfg.Options.WsConfig,
		Upload:               cfg.Options.Upload,
		OnlyAdmin:            cfg.Spec.OnlyAdmin,
		MobileSupported:      cfg.Options.MobileSupported,
		OIDC:                 cfg.Options.OIDC,
		ApiTimeout:           cfg.Options.ApiTimeout,
		RunAsUser:            cfg.Spec.RunAsUser,
		LoginOlaresCLI:       cfg.Permission.LoginOlaresCLI,
		AllowedOutboundPorts: cfg.Options.AllowedOutboundPorts,
		RequiredGPU:          cfg.Spec.RequiredGPU,
		PodGPUConsumePolicy:  cfg.Spec.PodGPUConsumePolicy,
		SubCharts:            cfg.Spec.SubCharts,
		ServiceAccountName:   cfg.Permission.ServiceAccount,
		Provider:             cfg.Provider,
		Type:                 cfg.ConfigType,
		Envs:                 cfg.Envs,
		Images:               cfg.Options.Images,
		AllowMultipleInstall: cfg.Options.AllowMultipleInstall,
		PodsSelectors:        podSelectors,
		HardwareRequirement:  cfg.Spec.Hardware,
		SharedEntrances:      cfg.SharedEntrances,
		SelectedGpuType:      opt.SelectedGpu,
		Accelerator:          cfg.Spec.Accelerator,
		SupportArch:          cfg.Spec.SupportArch,
		NeedsSharedAccess:    cfg.Options.NeedsSharedAccess,
		LLMGatewaySupported:  cfg.Options.LLMGatewaySupported,
		OverlayGateway:       cfg.OverlayGateway,
		WorkloadReplicas:     cfg.WorkloadReplicas,
		WorkloadOptions:      cfg.WorkloadOptions,
		TemplateOnly:         cfg.Options.TemplateOnly,
		Shared:               cfg.Options.Shared,
	}
	appConfig.OverlayGateway = appConfig.EffectiveOverlayGateway()

	// Shared apps are themselves the destination of cross-namespace shared
	// traffic and need the same downstream treatment (mesh sidecar,
	// NetworkPolicy, etc.) as v1 apps that opt in. Force the flag true for
	// shared apps regardless of manifest value so authors don't have to
	// remember to set it. v3+per-user apps honor the manifest value, like
	// v1 — the schema version alone does not imply shared traffic.
	if appConfig.IsShared() {
		appConfig.NeedsSharedAccess = true
	}

	// Resolve the effective requirement once based on manifest version +
	// selected GPU, so all downstream consumers see a single resolved value
	// in appConfig.Requirement regardless of the underlying manifest format.
	resolved, err := appConfig.ResolveRequirement(opt.SelectedGpu)
	if err != nil {
		return nil, chart, err
	}
	appConfig.Requirement = *resolved

	return appConfig, chart, nil
}

func getAppConfigFromConfigurationFile(opt *ConfigOptions, chartPath string) (*appcfg.ApplicationConfig, string, error) {
	cfg, err := oac.LoadAppConfiguration(
		chartPath,
		oac.WithOwner(opt.Owner),
		oac.WithAdmin(opt.Admin),
	)
	if err != nil {
		return nil, chartPath, err
	}
	app, chart, err := toApplicationConfig(opt, chartPath, cfg)
	if err != nil {
		return app, chart, err
	}
	if app.Credentials, err = credentialRequests(chartPath, cfg); err != nil {
		return nil, chart, err
	}
	// Shared apps may act for every user, so only the official index can
	// deliver one that reads credentials.
	if len(app.Credentials) > 0 && app.IsShared() && opt.MarketSource != constants.OfficialMarketSource {
		return nil, chart, fmt.Errorf("shared app %s requests saved credentials and must be installed from the official market", app.AppName)
	}
	// The pinned manifest module predates permission.userDirectory. Decode the
	// new field from modern manifests until the API upgrade lands. Legacy
	// template manifests are already handled by OAC.
	raw, err := os.ReadFile(filepath.Join(chartPath, oac.ManifestFileName))
	if err != nil {
		return nil, chart, err
	}
	versions, err := oac.PeekManifestVersions(raw)
	if err != nil {
		return nil, chart, err
	}
	version, err := semver.NewVersion(versions.OlaresManifestVersion)
	if err != nil || version.LessThan(semver.MustParse("0.12.0")) {
		return app, chart, nil
	}
	var manifest struct {
		Permission struct {
			UserDirectory bool `json:"userDirectory"`
		} `json:"permission"`
	}
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		return nil, chart, fmt.Errorf("parse user directory permission: %w", err)
	}
	app.UserDirectory = manifest.Permission.UserDirectory
	return app, chart, nil
}

func checkVersionFormat(constraint string) error {
	_, err := semver.NewConstraint(constraint)
	if err != nil {
		return err
	}
	return nil
}

// GetIndexAndDownloadChart downloads the chart for options and returns the
// local chart root. The chart lands in a fresh, immutable cache directory
// (see chart_cache.go), never in the shared ./charts/<rawAppName>.
//
// When market sent an exact reference (ChartURL + ChartDigest) that single
// package is fetched and verified. Otherwise the version is resolved from the
// repo's static-index.yaml as before.
func GetIndexAndDownloadChart(ctx context.Context, options *ConfigOptions) (string, error) {
	if options.RepoURL == "" {
		return "", fmt.Errorf("url info is empty, repo [%s]", options.RepoURL)
	}
	klog.Infof("GetIndexAndDownloadChart: app=%s rawApp=%s version=%q user=%v source=%v originOwner=%v exactRef=%t",
		options.App, options.RawAppName, options.Version, options.Owner, options.MarketSource, options.ChartOwner,
		options.ChartURL != "" && options.ChartDigest != "")

	if options.ChartURL != "" && options.ChartDigest != "" {
		if options.Version != "" && chartRefMatches(options.ChartURL, options.RawAppName, options.Version) {
			packageURL, err := resolveChartURL(options.RepoURL, options.ChartURL)
			if err != nil {
				return "", err
			}
			chartPath, err := downloadChartToCache(ctx, options, options.Version,
				chartPackageRef{url: packageURL, digest: options.ChartDigest})
			// A digest mismatch is fatal. A missing package (re-rendered
			// or not yet served) falls back to the index lookup below.
			if !errors.Is(err, errChartPackageNotFound) {
				return chartPath, err
			}
			klog.Warningf("chart reference missing, falling back to index lookup for %s %s", options.RawAppName, options.Version)
		} else {
			klog.Warningf("ignoring mismatched chart reference for %s version %q", options.RawAppName, options.Version)
		}
	}

	indexFileURL := strings.TrimRight(options.RepoURL, "/") + "/static-index.yaml"
	client, err := chartClient(options, indexFileURL)
	if err != nil {
		return "", err
	}
	resp, err := client.SetTimeout(10 * time.Second).R().SetContext(ctx).Get(indexFileURL)
	if err != nil {
		return "", errors.New("chart index request failed")
	}
	if resp.StatusCode() != 200 {
		return "", fmt.Errorf("unexpected chart index status code %d", resp.StatusCode())
	}

	index, err := loadIndex(resp.Body())
	if err != nil {
		klog.Errorf("Failed to load chart index err=%v", err)
		return "", err
	}

	klog.V(4).Info("Chart index loaded")
	// get specified version chart, if version is empty return the chart with the latest stable version
	chartVersion, err := index.Get(options.RawAppName, options.Version)

	if err != nil {
		klog.Errorf("Failed to get chart version err=%v app=%s rawApp=%s version=%s", err, options.App, options.RawAppName, options.Version)
		if errors.Is(err, repo.ErrNoChartName) {
			return "", ErrAppNotFoundInChartRepo
		}
		return "", err
	}
	if len(chartVersion.URLs) == 0 {
		return "", fmt.Errorf("chart %s-%s has no download url in index", options.RawAppName, chartVersion.Version)
	}

	klog.Infof("Success to find app chart from index app=%s rawApp=%s version=%s", options.App, options.RawAppName, chartVersion.Version)
	chartURL, err := repo.ResolveReferenceURL(options.RepoURL, chartVersion.URLs[0])
	if err != nil {
		return "", err
	}
	// The index's digest field is not a package hash, so nothing to verify.
	return downloadChartToCache(ctx, options, chartVersion.Version, chartPackageRef{url: chartURL})
}

func loadIndex(data []byte) (*repo.IndexFile, error) {
	i := &repo.IndexFile{}

	if len(data) == 0 {
		return i, repo.ErrEmptyIndexYaml
	}

	if err := yaml.UnmarshalStrict(data, i); err != nil {
		return i, err
	}

	for name, cvs := range i.Entries {
		for idx := len(cvs) - 1; idx >= 0; idx-- {
			if cvs[idx].APIVersion == "" {
				cvs[idx].APIVersion = chart.APIVersionV1
			}
			if err := cvs[idx].Validate(); err != nil {
				klog.Infof("Skipping loading invalid entry for chart name=%q version=%q err=%v", name, cvs[idx].Version, err)
				cvs = append(cvs[:idx], cvs[idx+1:]...)
			}
		}
	}
	i.SortEntries()
	if i.APIVersion == "" {
		return i, repo.ErrNoAPIVersion
	}
	return i, nil
}

func UpdateAppMgrState(ctx context.Context, name string, state v1alpha1.ApplicationManagerState) error {
	client, err := utils.GetClient()
	if err != nil {
		return err
	}
	var am *v1alpha1.ApplicationManager
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		am, err = client.AppV1alpha1().ApplicationManagers().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		now := metav1.Now()
		amCopy := am.DeepCopy()
		amCopy.Status.State = state
		amCopy.Status.UpdateTime = &now
		amCopy.Status.StatusTime = &now
		amCopy.Status.OpGeneration += 1
		_, err = client.AppV1alpha1().ApplicationManagers().Update(ctx, amCopy, metav1.UpdateOptions{})
		return err
	})
	return err
}

func formatCacheDir(s string) string {
	if s == "" {
		return s
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	if !strings.HasSuffix(s, "/") {
		s = s + "/"
	}
	return s
}

func FormatCacheDirs(dirs []string) []string {
	ret := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		ret = append(ret, formatCacheDir(dir))
	}
	return ret
}

func FormatAppEnvName(appName, appowner string) string {
	return fmt.Sprintf("%s-%s", appName, appowner)
}

func IsClonedApp(appName, rawAppName string) bool {
	if rawAppName != "" && rawAppName != appName {
		return true
	}
	return false
}

func AppTitle(config string) string {
	cfg := unmarshalApplicationConfig(config)
	if cfg == nil {
		return ""
	}
	return cfg.Title
}
func AppIcon(config string) string {
	cfg := unmarshalApplicationConfig(config)
	if cfg == nil {
		return ""
	}
	return cfg.Icon
}

func unmarshalApplicationConfig(config string) *appcfg.ApplicationConfig {
	var cfg appcfg.ApplicationConfig
	err := json.Unmarshal([]byte(config), &cfg)
	if err != nil {
		return nil
	}
	return &cfg
}

func GetRawAppName(AppName, rawAppName string) string {
	if rawAppName == "" {
		return AppName
	}
	return rawAppName

}

type portKey struct {
	port     int32
	protocol string
}

const (
	firstExposePort = 46800
	exposePortCount = 50000 - firstExposePort
)

func portProtocols(protocol string) []string {
	// The manifest omits a dual protocol, while the Application CRD
	// defaults it to the literal "tcp/udp".
	if protocol == "" || strings.EqualFold(protocol, "tcp/udp") {
		return []string{"tcp", "udp"}
	}
	return []string{strings.ToLower(protocol)}
}

func usedExposePorts(ctx context.Context, client appclient.AppV1alpha1Interface, ports []appcfg.ServicePort) (sets.Set[portKey], error) {
	used := sets.New[portKey]()
	record := func(ports []appcfg.ServicePort) {
		for _, p := range ports {
			if p.ExposePort == 0 {
				continue
			}
			for _, proto := range portProtocols(p.Protocol) {
				used.Insert(portKey{p.ExposePort, proto})
			}
		}
	}
	record(ports)

	// An install or upgrade persists its ports before Helm publishes the
	// Application. Read managers first to cover that handoff.
	managers, err := client.ApplicationManagers().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list application managers for port allocation: %w", err)
	}
	if managers.Continue != "" || managers.RemainingItemCount != nil && *managers.RemainingItemCount != 0 {
		return nil, errors.New("incomplete application manager inventory for port allocation")
	}
	for i := range managers.Items {
		am := &managers.Items[i]
		switch am.Status.State {
		case v1alpha1.Pending, v1alpha1.Downloading, v1alpha1.Installing, v1alpha1.Initializing,
			v1alpha1.UpgradePending, v1alpha1.UpgradeDownloading, v1alpha1.Upgrading:
		default:
			// Upgrade submission writes the new config before the runner
			// moves the manager out of its previous state.
			if !domain.OperationRequestPending(am, v1alpha1.UpgradeOp) {
				continue
			}
		}
		var cfg struct{ Ports []appcfg.ServicePort }
		if err := json.Unmarshal([]byte(am.Spec.Config), &cfg); err != nil {
			return nil, fmt.Errorf("read ports of application manager %q: %w", am.Name, err)
		}
		record(cfg.Ports)
	}
	apps, err := client.Applications().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list applications for port allocation: %w", err)
	}
	if apps.Continue != "" || apps.RemainingItemCount != nil && *apps.RemainingItemCount != 0 {
		return nil, errors.New("incomplete application inventory for port allocation")
	}
	for i := range apps.Items {
		record(apps.Items[i].Spec.Ports)
	}
	return used, nil
}

// A TCP dial from a meshed Pod can succeed at the outbound proxy even
// when the host has no listener. Allocate from the platform's port pool.
func allocateExposePort(used sets.Set[portKey], protocol string) (int32, error) {
	if protocol != "" && protocol != "tcp" && protocol != "udp" {
		return 0, fmt.Errorf("unsupported expose port protocol %q", protocol)
	}
	protocols := portProtocols(protocol)
	start := rand.Intn(exposePortCount)
candidate:
	for i := 0; i < exposePortCount; i++ {
		port := int32(firstExposePort + (start+i)%exposePortCount)
		for _, proto := range protocols {
			if used.Has(portKey{port, proto}) {
				continue candidate
			}
		}
		for _, proto := range protocols {
			used.Insert(portKey{port, proto})
		}
		return port, nil
	}
	return 0, fmt.Errorf("no available application port for %s in %d-%d",
		strings.Join(protocols, "/"), firstExposePort, firstExposePort+exposePortCount-1)
}

// SetExposePorts sets expose ports for app config.
func SetExposePorts(ctx context.Context, appConfig *appcfg.ApplicationConfig, prevPortsMap map[string]int32) error {
	if len(appConfig.Ports) == 0 {
		return nil
	}
	client, err := utils.GetClient()
	if err != nil {
		return err
	}
	return setExposePorts(ctx, client.AppV1alpha1(), appConfig, prevPortsMap)
}

func setExposePorts(ctx context.Context, client appclient.AppV1alpha1Interface, appConfig *appcfg.ApplicationConfig, prevPortsMap map[string]int32) error {
	ports := slices.Clone(appConfig.Ports)
	// Preserve upgrade assignments and account for fixed ports regardless of
	// manifest order before assigning any new ports.
	for i, p := range ports {
		if previous := prevPortsMap[p.Name]; p.Name != "" && previous != 0 {
			ports[i].ExposePort = previous
		}
	}

	if slices.ContainsFunc(ports, func(p appcfg.ServicePort) bool { return p.ExposePort == 0 }) {
		used, err := usedExposePorts(ctx, client, ports)
		if err != nil {
			return err
		}
		for i, p := range ports {
			if p.ExposePort != 0 {
				continue
			}
			ports[i].ExposePort, err = allocateExposePort(used, p.Protocol)
			if err != nil {
				return fmt.Errorf("allocate port %q: %w", p.Name, err)
			}
		}
	}
	copy(appConfig.Ports, ports)

	// add exposePort to tailscale acls
	for i := range appConfig.Ports {
		if appConfig.Ports[i].AddToTailscaleAcl {
			appConfig.TailScale.ACLs = append(appConfig.TailScale.ACLs, v1alpha1.ACL{
				Action: "accept",
				Src:    []string{"*"},
				Proto:  appConfig.Ports[i].Protocol,
				Dst:    []string{fmt.Sprintf("*:%d", appConfig.Ports[i].ExposePort)},
			})
		}
	}
	return nil
}

// BuildPrevPortsMap builds a map of port name -> expose port from previous config.
func BuildPrevPortsMap(prevConfig *appcfg.ApplicationConfig) map[string]int32 {
	if prevConfig == nil {
		return nil
	}
	m := make(map[string]int32)
	for _, p := range prevConfig.Ports {
		if p.Name != "" && p.ExposePort != 0 {
			m[p.Name] = p.ExposePort
		}
	}
	return m
}

func MatchesAppNamespace(ns *corev1.Namespace, app, user string, sharedChart bool) bool {
	installer := ns.Labels[constants.ApplicationInstallUserLabel]
	owner := ns.Labels[security.NamespaceOwnerLabel]
	shared := sharedChart && ns.Labels[security.NamespaceSharedLabel] == "true"
	return app != "" && user != "" && ns.Labels[constants.ApplicationNameLabel] == app &&
		installer != "" && (owner == "" || owner == installer) && (shared || installer == user)
}
