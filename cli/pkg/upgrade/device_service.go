package upgrade

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	helmLoader "helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/releaseutil"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const (
	deviceNamespace      = common.NamespaceOsFramework
	deviceDeployment     = "device"
	deviceContainer      = "device"
	deviceImportSA       = "device-import"
	settingsSecret       = "user-service-secrets"
	projectedAnnotation  = "lldap.bytetrade.io/projected"
	lldapSwitchesConfig  = "lldap-switches"
	lldapSwitchNamespace = common.NamespaceOsPlatform
)

// The device service and the identity it trusts are applied ahead of the
// os-framework release, so the service is ready before authelia changes.
var deviceManifestFiles = []string{"device_deploy.yaml", "auth_backend_identity.yaml"}

// deviceUpgradeGates holds back the migration steps whose counterpart has not
// shipped yet: the lldap session projector, the authelia takeover, and the
// lldap build that reads the switches. Each step is skipped while its gate is
// off; the devices2 import depends only on the device service and Settings.
var deviceUpgradeGates = struct {
	projection    bool
	takeover      bool
	lldapSwitches bool
}{}

var iamUsersGVR = schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}

func deployDeviceServiceTasks() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "DeployDeviceService",
			Action: new(deployDeviceService),
			Retry:  10,
			Delay:  15 * time.Second,
		},
	}
}

func deviceMigrationTasks() []task.Interface {
	return []task.Interface{
		&task.LocalTask{
			Name:   "WaitForSessionProjection",
			Action: new(waitForSessionProjection),
			Retry:  60,
			Delay:  10 * time.Second,
		},
		&task.LocalTask{
			Name:   "WaitForSessionTakeover",
			Action: new(waitForSessionTakeover),
			Retry:  60,
			Delay:  10 * time.Second,
		},
		&task.LocalTask{
			Name:   "ImportLegacyDevices",
			Action: new(importLegacyDevices),
			Retry:  5,
			Delay:  15 * time.Second,
		},
		&task.LocalTask{
			Name:   "EnableLLDAPSwitches",
			Action: new(enableLLDAPSwitches),
			Retry:  5,
			Delay:  10 * time.Second,
		},
	}
}

type deployDeviceService struct {
	common.KubeAction
}

func (a *deployDeviceService) Execute(runtime connector.Runtime) error {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	manifest, err := renderFrameworkRelease(ctx, cfg, path.Join(runtime.GetInstallerDir(), "wizard", "config", "os-framework"))
	if err != nil {
		return err
	}
	objs, err := deviceObjects(manifest)
	if err != nil {
		return err
	}
	if len(objs) == 0 {
		return fmt.Errorf("os-framework chart renders no device service objects")
	}
	c, err := ctrlclient.New(cfg, ctrlclient.Options{})
	if err != nil {
		return err
	}
	for _, obj := range objs {
		if err := c.Patch(ctx, obj, ctrlclient.Apply, ctrlclient.ForceOwnership, ctrlclient.FieldOwner("olares-upgrade")); err != nil {
			return fmt.Errorf("apply %s %s: %w", obj.GetKind(), obj.GetName(), err)
		}
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	for {
		d, err := kube.AppsV1().Deployments(deviceNamespace).Get(ctx, deviceDeployment, metav1.GetOptions{})
		if err == nil && deploymentReady(d) {
			logger.Info("device service is ready")
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("device service not ready: %w", ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}
}

// renderFrameworkRelease returns the manifest the coming os-framework upgrade
// will apply, rendered against the cluster so lookups see existing Secrets.
func renderFrameworkRelease(ctx context.Context, cfg *rest.Config, chartPath string) (string, error) {
	actionConfig, _, err := utils.InitConfig(cfg, common.NamespaceOsFramework)
	if err != nil {
		return "", err
	}
	chart, err := helmLoader.Load(chartPath)
	if err != nil {
		return "", err
	}
	client := action.NewUpgrade(actionConfig)
	client.Namespace = common.NamespaceOsFramework
	client.DryRun = true
	client.DryRunOption = "server"
	client.ReuseValues = true
	rel, err := client.RunWithContext(ctx, common.ChartNameOSFramework, chart, nil)
	if err != nil {
		return "", fmt.Errorf("render os-framework: %w", err)
	}
	return rel.Manifest, nil
}

// deviceObjects picks the device service objects out of a release manifest
// and marks them as owned by the os-framework release, so the release adopts
// them instead of refusing to overwrite them.
func deviceObjects(manifest string) ([]*unstructured.Unstructured, error) {
	docs := releaseutil.SplitManifests(manifest)
	keys := make([]string, 0, len(docs))
	for k := range docs {
		keys = append(keys, k)
	}
	sort.Sort(releaseutil.BySplitManifestsOrder(keys))
	var out []*unstructured.Unstructured
	for _, k := range keys {
		doc := docs[k]
		if !fromTemplate(doc, deviceManifestFiles) {
			continue
		}
		var m map[string]interface{}
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil {
			return nil, err
		}
		if len(m) == 0 {
			continue
		}
		obj := &unstructured.Unstructured{Object: m}
		labels := obj.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels["app.kubernetes.io/managed-by"] = "Helm"
		obj.SetLabels(labels)
		ann := obj.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann["meta.helm.sh/release-name"] = common.ChartNameOSFramework
		ann["meta.helm.sh/release-namespace"] = common.NamespaceOsFramework
		obj.SetAnnotations(ann)
		if obj.GetNamespace() == "" && namespaced(obj.GetKind()) {
			obj.SetNamespace(common.NamespaceOsFramework)
		}
		out = append(out, obj)
	}
	return out, nil
}

func fromTemplate(doc string, files []string) bool {
	for _, line := range strings.SplitN(doc, "\n", 3) {
		src, ok := strings.CutPrefix(strings.TrimSpace(line), "# Source: ")
		if !ok {
			continue
		}
		for _, f := range files {
			if strings.HasSuffix(src, "/"+f) {
				return true
			}
		}
	}
	return false
}

func namespaced(kind string) bool {
	switch kind {
	case "ClusterRole", "ClusterRoleBinding", "Namespace", "CustomResourceDefinition":
		return false
	}
	return true
}

func deploymentReady(d *appsv1.Deployment) bool {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	return d.Status.ObservedGeneration >= d.Generation &&
		d.Status.UpdatedReplicas == want &&
		d.Status.AvailableReplicas >= want &&
		d.Status.ReadyReplicas >= want
}

type deviceClients struct {
	cfg  *rest.Config
	kube kubernetes.Interface
	dyn  dynamic.Interface
}

func newDeviceClients() (*deviceClients, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, err
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &deviceClients{cfg: cfg, kube: kube, dyn: dyn}, nil
}

type waitForSessionProjection struct {
	common.KubeAction
}

func (a *waitForSessionProjection) Execute(runtime connector.Runtime) error {
	if !deviceUpgradeGates.projection {
		logger.Info("session projection check is not enabled in this release, skipping")
		return nil
	}
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return checkSessionProjection(ctx, c.dyn)
}

// checkSessionProjection fails until every user carries the projector's mark.
func checkSessionProjection(ctx context.Context, dyn dynamic.Interface) error {
	list, err := dyn.Resource(iamUsersGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	var pending []string
	for _, u := range list.Items {
		if u.GetAnnotations()[projectedAnnotation] != "true" {
			pending = append(pending, u.GetName())
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("sessions of %d user(s) not projected yet: %s", len(pending), strings.Join(pending, ", "))
	}
	return nil
}

type waitForSessionTakeover struct {
	common.KubeAction
}

func (a *waitForSessionTakeover) Execute(runtime connector.Runtime) error {
	if !deviceUpgradeGates.takeover {
		logger.Info("session takeover check is not enabled in this release, skipping")
		return nil
	}
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return checkTakeover(ctx, c.kube, func(ctx context.Context, pod string, cmd []string) error {
		return execInPod(ctx, c.cfg, c.kube, deviceNamespace, pod, deviceContainer, cmd)
	})
}

type podExec func(ctx context.Context, pod string, cmd []string) error

// checkTakeover runs `device takeover-status` in a ready device service Pod;
// the command exits non-zero until the takeover mark is written.
func checkTakeover(ctx context.Context, kube kubernetes.Interface, exec podExec) error {
	pods, err := kube.CoreV1().Pods(deviceNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app=" + deviceDeployment})
	if err != nil {
		return err
	}
	for _, p := range pods.Items {
		if p.Status.Phase != corev1.PodRunning || p.DeletionTimestamp != nil || !podReady(&p) {
			continue
		}
		if err := exec(ctx, p.Name, []string{"device", "takeover-status"}); err != nil {
			return fmt.Errorf("session takeover not done: %w", err)
		}
		return nil
	}
	return fmt.Errorf("no ready device service pod")
}

func podReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func execInPod(ctx context.Context, cfg *rest.Config, kube kubernetes.Interface, ns, pod, container string, cmd []string) error {
	req := kube.CoreV1().RESTClient().Post().Resource("pods").Namespace(ns).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: cmd, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	exec, err := remotecommand.NewSPDYExecutor(cfg, "POST", req.URL())
	if err != nil {
		return err
	}
	var stdout, stderr bytes.Buffer
	if err := exec.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &stdout, Stderr: &stderr}); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

type importLegacyDevices struct {
	common.KubeAction
}

func (a *importLegacyDevices) Execute(runtime connector.Runtime) error {
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	return importAllLegacyDevices(ctx, c.kube, c.dyn, 5*time.Second)
}

// importAllLegacyDevices runs one import Job per user, one user at a time.
// Users without a Settings Secret were never activated and have no devices2.
func importAllLegacyDevices(ctx context.Context, kube kubernetes.Interface, dyn dynamic.Interface, poll time.Duration) error {
	d, err := kube.AppsV1().Deployments(deviceNamespace).Get(ctx, deviceDeployment, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get device service: %w", err)
	}
	var tmpl *corev1.Container
	for i := range d.Spec.Template.Spec.Containers {
		if d.Spec.Template.Spec.Containers[i].Name == deviceContainer {
			tmpl = &d.Spec.Template.Spec.Containers[i]
		}
	}
	if tmpl == nil {
		return fmt.Errorf("device service has no %q container", deviceContainer)
	}
	users, err := dyn.Resource(iamUsersGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, u := range users.Items {
		user := u.GetName()
		_, err := kube.CoreV1().Secrets("user-space-"+user).Get(ctx, settingsSecret, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			logger.Infof("user %s has no settings secret, skipping devices2 import", user)
			continue
		}
		if err != nil {
			return err
		}
		if err := runImportJob(ctx, kube, importJob(user, tmpl), poll); err != nil {
			return fmt.Errorf("import devices2 of %s: %w", user, err)
		}
		logger.Infof("imported devices2 of %s", user)
	}
	return nil
}

func importJobName(user string) string {
	name := "device-import-" + user
	if len(name) > 63 {
		name = strings.TrimRight(name[:63], "-")
	}
	return name
}

func importJob(user string, tmpl *corev1.Container) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      importJobName(user),
			Namespace: deviceNamespace,
			Labels:    map[string]string{"app": "device-import"},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            ptr.To[int32](2),
			TTLSecondsAfterFinished: ptr.To[int32](24 * 3600),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "device-import"}},
				Spec: corev1.PodSpec{
					ServiceAccountName: deviceImportSA,
					RestartPolicy:      corev1.RestartPolicyNever,
					Containers: []corev1.Container{{
						Name:            "import",
						Image:           tmpl.Image,
						ImagePullPolicy: tmpl.ImagePullPolicy,
						Args:            []string{"import-devices2", "--user", user},
						Env:             tmpl.Env,
					}},
				},
			},
		},
	}
}

// runImportJob creates the Job unless an earlier attempt already succeeded,
// replaces a failed one, and waits for it to finish. The import itself is
// idempotent, so rerunning a Job is always safe.
func runImportJob(ctx context.Context, kube kubernetes.Interface, job *batchv1.Job, poll time.Duration) error {
	jobs := kube.BatchV1().Jobs(job.Namespace)
	for {
		cur, err := jobs.Get(ctx, job.Name, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
			if _, err := jobs.Create(ctx, job, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
				return err
			}
		case err != nil:
			return err
		case jobDone(cur, batchv1.JobComplete):
			return nil
		case jobDone(cur, batchv1.JobFailed):
			if err := jobs.Delete(ctx, job.Name, metav1.DeleteOptions{PropagationPolicy: ptr.To(metav1.DeletePropagationBackground)}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
			return fmt.Errorf("job %s failed, it will be recreated", job.Name)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("job %s did not finish: %w", job.Name, ctx.Err())
		case <-time.After(poll):
		}
	}
}

func jobDone(j *batchv1.Job, t batchv1.JobConditionType) bool {
	for _, c := range j.Status.Conditions {
		if c.Type == t && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

type enableLLDAPSwitches struct {
	common.KubeAction
}

func (a *enableLLDAPSwitches) Execute(runtime connector.Runtime) error {
	if !deviceUpgradeGates.lldapSwitches {
		logger.Info("lldap switches are not enabled in this release, skipping")
		return nil
	}
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return setLLDAPSwitches(ctx, c.kube)
}

// setLLDAPSwitches stops lldap from storing token text and lets only
// authelia write sessions. lldap rereads the ConfigMap without a restart.
func setLLDAPSwitches(ctx context.Context, kube kubernetes.Interface) error {
	want := map[string]string{"store_token_text": "false", "writes_only_authelia": "true"}
	cms := kube.CoreV1().ConfigMaps(lldapSwitchNamespace)
	cm, err := cms.Get(ctx, lldapSwitchesConfig, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = cms.Create(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: lldapSwitchesConfig, Namespace: lldapSwitchNamespace},
			Data:       want,
		}, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	for k, v := range want {
		cm.Data[k] = v
	}
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}
