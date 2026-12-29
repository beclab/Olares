package upgrade

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/logger"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
)

const (
	deviceNamespace    = common.NamespaceOsFramework
	deviceDeployment   = "device"
	deviceContainer    = "device"
	deviceImportSA     = "device-import"
	settingsSecret     = "user-service-secrets"
	userUUIDAnnotation = "bytetrade.io/lldap-user-uuid"
	lldapName          = "lldap"
	stopLegacyList     = "LLDAP_DISABLE_LEGACY_TOKEN_LIST"
	restrictLLDAP      = "LLDAP_AUTHELIA_SERVICE_ACCOUNT_ONLY"
)

var iamUsersGVR = schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}

// The framework chart installs device and Authelia together. Helm does not
// wait for readiness. Authelia's /readyz includes session takeover.
func autheliaReadyTask() task.Interface {
	return &task.LocalTask{
		Name:   "WaitForAutheliaReady",
		Action: new(waitForAutheliaReady),
		Retry:  90,
		Delay:  10 * time.Second,
	}
}

type waitForAutheliaReady struct{ common.KubeAction }

func (*waitForAutheliaReady) Execute(_ connector.Runtime) error {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return checkAutheliaReady(ctx, kube)
}

func checkAutheliaReady(ctx context.Context, kube kubernetes.Interface) error {
	d, err := kube.AppsV1().Deployments(deviceNamespace).Get(ctx, "authelia-backend", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get Authelia deployment: %w", err)
	}
	// A legacy Deployment without a readiness probe can be marked available
	// as soon as its process starts, before any sessions have been copied.
	if !hasTakeoverProbe(d) {
		return fmt.Errorf("Authelia deployment is missing the /readyz takeover probe")
	}
	if d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		return fmt.Errorf("Authelia must use Recreate for session takeover")
	}
	if !deploymentReady(d) {
		return fmt.Errorf("waiting for the current Authelia deployment to complete session takeover")
	}
	return nil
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
			Name:   "DisableLLDAPLegacyTokenList",
			Action: &enableLLDAPSwitch{name: stopLegacyList},
			Retry:  5,
			Delay:  10 * time.Second,
		},
		&task.LocalTask{
			Name:   "EnableLLDAPSwitches",
			Action: &enableLLDAPSwitch{name: restrictLLDAP},
			Retry:  5,
			Delay:  10 * time.Second,
		},
	}
}

func hasTakeoverProbe(d *appsv1.Deployment) bool {
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Name == "authelia" && c.ReadinessProbe != nil && c.ReadinessProbe.HTTPGet != nil {
			return c.ReadinessProbe.HTTPGet.Path == "/readyz"
		}
	}
	return false
}

func deploymentReady(d *appsv1.Deployment) bool {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	return want > 0 && d.DeletionTimestamp == nil && d.Status.ObservedGeneration >= d.Generation &&
		d.Status.Replicas == want &&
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
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return c.checkProjectionAndClaims(ctx)
}

// The projector owns User CRDs by directory UUID. A valid annotation on
// its own can still refer to an earlier account with the same name.
func (c *deviceClients) checkProjectionAndClaims(ctx context.Context) error {
	raw, err := c.kube.CoreV1().Services(common.NamespaceOsPlatform).
		ProxyGet("http", "lldap-service", "17171", "readonly/snapshot", nil).DoRaw(ctx)
	if err != nil {
		return fmt.Errorf("read LLDAP directory snapshot: %w", err)
	}
	var snapshot struct {
		Users []struct {
			ID   string `json:"id"`
			UUID string `json:"uuid"`
		} `json:"users"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil || len(snapshot.Users) == 0 {
		return fmt.Errorf("LLDAP directory snapshot is invalid or empty")
	}
	directory := make(map[string]string, len(snapshot.Users))
	for _, u := range snapshot.Users {
		if _, duplicate := directory[u.ID]; duplicate || u.ID == "" {
			return fmt.Errorf("LLDAP directory snapshot has an ambiguous user identity")
		}
		directory[u.ID] = u.UUID
	}
	if err := checkSessionProjection(ctx, c.dyn, directory); err != nil {
		return err
	}
	return checkCredentialClaim(ctx, c.kube)
}

// app-service writes this record after scanning installed credentials. A
// container restart preserves the pod UID, so also check the scan timestamp.
func checkCredentialClaim(ctx context.Context, kube kubernetes.Interface) error {
	core := kube.CoreV1()
	record, err := core.ConfigMaps(deviceNamespace).Get(ctx, "olares-cli-credential-claim", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read application credential claim: %w", err)
	}
	pod, err := core.Pods(deviceNamespace).Get(ctx, "app-service-0", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read current app-service pod: %w", err)
	}
	data := record.Data
	if pod.DeletionTimestamp != nil || !podReady(pod) || pod.UID == "" || data["pod_uid"] != string(pod.UID) ||
		data["complete"] != "true" || data["pending"] != "0" {
		return fmt.Errorf("waiting for the current app-service pod to finish claiming credentials")
	}
	finished, err := time.Parse(time.RFC3339Nano, data["last_scan_finished"])
	for _, s := range pod.Status.ContainerStatuses {
		if s.Name == "app-service" && s.Ready && s.State.Running != nil && err == nil &&
			!s.State.Running.StartedAt.IsZero() && !finished.Before(s.State.Running.StartedAt.Time) {
			return nil
		}
	}
	return fmt.Errorf("waiting for a credential scan from the current app-service container")
}

// Match listUsersToUpgrade even before Kubernetes sets deletionTimestamp.
func isDeletingUser(u *unstructured.Unstructured) bool {
	state, _, _ := unstructured.NestedString(u.Object, "status", "state")
	return u.GetDeletionTimestamp() != nil || state == "Deleting"
}

// Extra directory accounts (e.g. LLDAP's built-in admin) need no User CRD.
func checkSessionProjection(ctx context.Context, dyn dynamic.Interface, directory map[string]string) error {
	list, err := dyn.Resource(iamUsersGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	var pending []string
	for _, u := range list.Items {
		if isDeletingUser(&u) {
			continue
		}
		value := u.GetAnnotations()[userUUIDAnnotation]
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil || id.String() != value || directory[u.GetName()] != value {
			pending = append(pending, u.GetName())
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("%d User CRD(s) missing a matching LLDAP UUID: %s", len(pending), strings.Join(pending, ", "))
	}
	return nil
}

type waitForSessionTakeover struct {
	common.KubeAction
}

func (a *waitForSessionTakeover) Execute(runtime connector.Runtime) error {
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return c.checkCurrentTakeover(ctx)
}

func (c *deviceClients) checkCurrentTakeover(ctx context.Context) error {
	if err := checkAutheliaReady(ctx, c.kube); err != nil {
		return err
	}
	d, err := c.kube.AppsV1().Deployments(deviceNamespace).Get(ctx, deviceDeployment, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !deploymentReady(d) {
		return fmt.Errorf("waiting for the current device deployment")
	}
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
		if isDeletingUser(&u) {
			continue
		}
		user := u.GetName()
		_, err := kube.CoreV1().Secrets("user-space-"+user).Get(ctx, settingsSecret, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			logger.Infof("user %s has no settings secret, skipping devices2 import", user)
			continue
		}
		if err != nil {
			return err
		}
		// Earlier imports can take minutes. Never import for a deleted or replaced user.
		current, err := dyn.Resource(iamUsersGVR).Get(ctx, user, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("recheck user %s before devices2 import: %w", user, err)
		}
		if current.GetUID() != u.GetUID() || isDeletingUser(current) {
			continue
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

type enableLLDAPSwitch struct {
	common.KubeAction
	name string
}

func (a *enableLLDAPSwitch) Execute(runtime connector.Runtime) error {
	c, err := newDeviceClients()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// Tasks can resume after a failed import or a component restart.
	if err := c.checkProjectionAndClaims(ctx); err != nil {
		return err
	}
	if err := c.checkCurrentTakeover(ctx); err != nil {
		return err
	}
	if a.name == restrictLLDAP {
		if err := checkLLDAPCallers(ctx, c.kube); err != nil {
			return fmt.Errorf("cannot restrict LLDAP callers: %w", err)
		}
	}
	return setLLDAPSwitch(ctx, c.kube, a.name, 5*time.Second)
}

// LLDAP reads these options at startup. Never erase historical plaintext here:
// that separate, irreversible operation requires an explicit maintenance decision.
func setLLDAPSwitch(ctx context.Context, kube kubernetes.Interface, name string, interval time.Duration) error {
	if name != stopLegacyList && name != restrictLLDAP {
		return fmt.Errorf("unsupported LLDAP upgrade switch %q", name)
	}
	deployments := kube.AppsV1().Deployments(common.NamespaceOsPlatform)
	d, err := deployments.Get(ctx, lldapName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	c, err := lldapContainer(d)
	if err != nil {
		return err
	}
	if d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType ||
		c.ReadinessProbe == nil || c.ReadinessProbe.HTTPGet == nil || c.ReadinessProbe.HTTPGet.Path != "/health" {
		return fmt.Errorf("LLDAP requires Recreate and a /health readiness probe before cutover")
	}
	index := -1
	stopped := false
	for i, v := range c.Env {
		if v.Name == stopLegacyList {
			stopped = v.Value == "true" && v.ValueFrom == nil
		}
		if v.Name == name {
			if index >= 0 {
				return fmt.Errorf("duplicate LLDAP setting %s", name)
			}
			index = i
		}
	}
	if name == restrictLLDAP && !stopped {
		return fmt.Errorf("LLDAP legacy token list must be disabled before restricting callers")
	}
	if index < 0 || c.Env[index].Value != "true" || c.Env[index].ValueFrom != nil {
		if !deploymentReady(d) {
			return fmt.Errorf("waiting for the previous LLDAP rollout before setting %s", name)
		}
		value := corev1.EnvVar{Name: name, Value: "true"}
		if index < 0 {
			c.Env = append(c.Env, value)
		} else {
			c.Env[index] = value
		}
		d, err = deployments.Update(ctx, d, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
	}
	// Also wait on retries after a successful write and an interrupted rollout.
	return wait.PollUntilContextCancel(ctx, interval, true, func(ctx context.Context) (bool, error) {
		current, err := deployments.Get(ctx, lldapName, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		if current.UID != d.UID || current.Generation != d.Generation {
			return false, fmt.Errorf("LLDAP deployment changed during security rollout")
		}
		if !deploymentReady(current) {
			return false, nil
		}
		active, err := lldapContainer(current)
		if err != nil {
			return false, err
		}
		for _, v := range active.Env {
			if v.Name == name && v.Value == "true" && v.ValueFrom == nil {
				logger.Infof("LLDAP %s=true generation %d ready at %s", name, current.Generation, time.Now().UTC().Format(time.RFC3339))
				return true, nil
			}
		}
		return false, fmt.Errorf("LLDAP did not retain setting %s", name)
	})
}

func lldapContainer(d *appsv1.Deployment) (*corev1.Container, error) {
	for i := range d.Spec.Template.Spec.Containers {
		c := &d.Spec.Template.Spec.Containers[i]
		if c.Name == lldapName {
			return c, nil
		}
	}
	return nil, fmt.Errorf("LLDAP deployment has no %q container", lldapName)
}
