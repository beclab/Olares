package upgrade

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

const (
	legacyAuthEnv      = "NATS_AUTH_ACCEPT_LEGACY"
	authSubjectEnv     = "NATS_SUBJECT_FOR_USERS"
	receiverSubjectEnv = "NATS_SUBJECT_SYSTEM_AUTH"
)

// os-framework updates the subscriber and the publisher in a single Helm
// release. An old publisher must still have a listener until Recreate finishes.
type authNotifications struct {
	common.KubeAction
	finish bool
}

func notificationTask(finish bool) task.Interface {
	name := "PrepareAuthNotifications"
	if finish {
		name = "FinishAuthNotifications"
	}
	return &task.LocalTask{Name: name, Action: &authNotifications{finish: finish}, Retry: 5, Delay: 10 * time.Second}
}

func (a *authNotifications) Execute(runtime connector.Runtime) error {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	k, err := client.New(cfg, client.Options{})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	base := filepath.Join(runtime.GetInstallerDir(), "wizard", "config", "os-framework", "templates", "deploy")
	target, err := notificationTarget(base)
	if err != nil {
		return err
	}
	if !a.finish {
		// A standalone framework upgrade must not stop the old Auth if the
		// replacement has no Device service to take over its sessions.
		if _, err := os.Stat(filepath.Join(base, "device_deploy.yaml")); os.IsNotExist(err) {
			var ep corev1.Endpoints
			if err := k.Get(ctx, client.ObjectKey{Namespace: common.NamespaceOsFramework, Name: "device"}, &ep); err != nil {
				return fmt.Errorf("no packaged Device, checking existing service before Auth takeover: %w", err)
			}
			if !slices.ContainsFunc(ep.Subsets, func(s corev1.EndpointSubset) bool { return len(s.Addresses) > 0 }) {
				return fmt.Errorf("no ready Device endpoint for Auth takeover")
			}
		} else if err != nil {
			return err
		}
	}
	core, err := coreclient.NewForConfig(cfg)
	if err != nil {
		return err
	}
	if err := cutoverNotifications(ctx, k, target, a.finish); err != nil {
		return err
	}
	// MiddlewareRequest has no observed generation. A ready HTTP port alone
	// does not prove that the broker accepted the new subscription.
	err = wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		var pods corev1.PodList
		if err := k.List(ctx, &pods, client.InNamespace(common.NamespaceOsFramework), client.MatchingLabels{"app": "notifications-server"}); err != nil {
			return false, err
		}
		data, err := core.Pods(common.NamespaceOsPlatform).ProxyGet("", "nats-0", "8222", "connz", map[string]string{"subs": "1", "limit": "1024"}).DoRaw(ctx)
		if err != nil {
			return false, fmt.Errorf("check auth subscription: %w", err)
		}
		return authSubscribed(data, pods.Items)
	})
	if err != nil {
		return fmt.Errorf("waiting for notifications-server to subscribe to os.auth.*: %w", err)
	}
	return nil
}

func authSubscribed(data []byte, pods []corev1.Pod) (bool, error) {
	var result struct {
		Connections []struct {
			IP       string
			Subjects []string `json:"subscriptions_list"`
		}
		Total int
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return false, err
	}
	if result.Total > len(result.Connections) {
		return false, fmt.Errorf("incomplete NATS connection list")
	}
	count := 0
	for _, c := range result.Connections {
		if !slices.Contains(c.Subjects, "os.auth.*") {
			continue
		}
		if !slices.Contains(c.Subjects, "os.users") || !slices.ContainsFunc(pods, func(p corev1.Pod) bool { return p.DeletionTimestamp == nil && c.IP != "" && p.Status.PodIP == c.IP }) {
			return false, nil
		}
		count++
	}
	return count == 1, nil
}

// Read the packaged image, including any registry rewrite. Never reapply the
// rendered Secret, credentials or unrelated fields to a running installation.
func notificationTarget(base string) (corev1.Container, error) {
	const name = "templates/notification_deploy.yaml"
	b, err := os.ReadFile(filepath.Join(base, filepath.Base(name)))
	if err != nil {
		return corev1.Container{}, err
	}
	c := &chart.Chart{Metadata: &chart.Metadata{Name: "os-framework", Version: "1.0.0"}, Templates: []*chart.File{{Name: name, Data: b}}}
	out, err := engine.Render(c, map[string]any{"Release": map[string]any{"Namespace": common.NamespaceOsFramework, "IsUpgrade": true}, "Values": map[string]any{}})
	if err != nil {
		return corev1.Container{}, err
	}
	for _, doc := range strings.Split(out[c.Name()+"/"+name], "\n---") {
		var d appsv1.Deployment
		if err = yaml.Unmarshal([]byte(doc), &d); err != nil {
			return corev1.Container{}, err
		}
		if d.Kind != "Deployment" || d.Name != "notifications-server" {
			continue
		}
		for _, c := range d.Spec.Template.Spec.Containers {
			if c.Name == "notifications-api" && notificationEnv(c, receiverSubjectEnv) == "os.auth.*" && c.Image != "" {
				return c, nil
			}
		}
	}
	return corev1.Container{}, fmt.Errorf("missing authentication subscriber in %s", name)
}

func notificationEnv(c corev1.Container, key string) string {
	for _, e := range c.Env {
		if e.Name == key {
			return e.Value
		}
	}
	return ""
}

func setNotificationEnv(c *corev1.Container, key, value string) {
	if value == "" {
		c.Env = slices.DeleteFunc(c.Env, func(e corev1.EnvVar) bool { return e.Name == key })
		return
	}
	for i, e := range c.Env {
		if e.Name == key {
			c.Env[i] = corev1.EnvVar{Name: key, Value: value}
			return
		}
	}
	c.Env = append(c.Env, corev1.EnvVar{Name: key, Value: value})
}

func notificationDeployment(ctx context.Context, k client.Client, name, container string) (*appsv1.Deployment, *corev1.Container, error) {
	d := &appsv1.Deployment{}
	if err := k.Get(ctx, client.ObjectKey{Namespace: common.NamespaceOsFramework, Name: name}, d); err != nil {
		return nil, nil, err
	}
	for i := range d.Spec.Template.Spec.Containers {
		c := &d.Spec.Template.Spec.Containers[i]
		if c.Name == container {
			return d, c, nil
		}
	}
	return nil, nil, fmt.Errorf("container %s not found in %s", container, name)
}

func waitNotificationRollout(ctx context.Context, k client.Client, d *appsv1.Deployment) error {
	return wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		var live appsv1.Deployment
		if err := k.Get(ctx, client.ObjectKeyFromObject(d), &live); err != nil {
			return false, err
		}
		if live.UID != d.UID || live.Generation != d.Generation {
			return false, fmt.Errorf("%s changed during authentication cutover", d.Name)
		}
		return deploymentReady(&live), nil
	})
}

func ensureNotificationPermission(ctx context.Context, k client.Client, name, subject, pub, sub string) error {
	m := &unstructured.Unstructured{}
	m.SetAPIVersion("apr.bytetrade.io/v1alpha1")
	m.SetKind("MiddlewareRequest")
	if err := k.Get(ctx, client.ObjectKey{Namespace: common.NamespaceOsFramework, Name: name}, m); err != nil {
		return err
	}
	subjects, ok, err := unstructured.NestedSlice(m.Object, "spec", "nats", "subjects")
	if err != nil || !ok {
		return fmt.Errorf("invalid NATS subjects in %s", name)
	}
	rule := map[string]any{"name": subject, "permission": map[string]any{"pub": pub, "sub": sub}}
	for _, v := range subjects {
		x, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid NATS rule in %s", name)
		}
		if x["name"] == subject {
			if !reflect.DeepEqual(x["permission"], rule["permission"]) {
				return fmt.Errorf("unexpected %s permission in %s", subject, name)
			}
			return nil
		}
	}
	if err := unstructured.SetNestedSlice(m.Object, append(subjects, rule), "spec", "nats", "subjects"); err != nil {
		return err
	}
	return k.Update(ctx, m)
}

func cutoverNotifications(ctx context.Context, k client.Client, target corev1.Container, finish bool) error {
	auth, publisher, err := notificationDeployment(ctx, k, "authelia-backend", "authelia")
	if err != nil {
		return err
	}
	receiver, c, err := notificationDeployment(ctx, k, "notifications-server", "notifications-api")
	if err != nil {
		return err
	}
	// The split publisher defaults to os.auth.<username>. Daily may have
	// that subject explicitly set. A legacy pod has no takeover probe.
	subject := notificationEnv(*publisher, authSubjectEnv)
	old := subject == "os.users"
	split := (subject == "" || subject == "os.auth.<username>") && hasTakeoverProbe(auth)
	if !finish && !old {
		if !split || notificationEnv(*c, receiverSubjectEnv) != "os.auth.*" {
			return fmt.Errorf("unexpected authentication notification subjects")
		}
		return waitNotificationRollout(ctx, k, receiver)
	}
	before := receiver.DeepCopy()
	if finish {
		if !split || c.Image != target.Image || notificationEnv(*c, receiverSubjectEnv) != "os.auth.*" {
			return fmt.Errorf("authentication event cutover incomplete")
		}
		// WaitForAutheliaReady ran just before this task. Check the current
		// generation again in case another rollout started in between.
		if !deploymentReady(auth) {
			return fmt.Errorf("Authelia is not ready to stop legacy notifications")
		}
		setNotificationEnv(c, legacyAuthEnv, "")
	} else {
		if notificationEnv(*c, "NATS_SUBJECT_SYSTEM_USERS") != "os.users" {
			return fmt.Errorf("missing legacy users subscription")
		}
		if err = ensureNotificationPermission(ctx, k, "notifications-nats", "auth.*", "deny", "allow"); err != nil {
			return err
		}
		if err = ensureNotificationPermission(ctx, k, "authelia-nats", "auth.*", "allow", "deny"); err != nil {
			return err
		}
		// The 1.12.9 chart also adds the inventory subscription. Stage both
		// in template order so Helm does not Recreate the subscriber while
		// switching publishers. Preserve credentials and local additions.
		if notificationEnv(target, "NATS_SUBJECT_DEVICE_INVENTORY") == "os.device.inventory.*" {
			if err := ensureNotificationPermission(ctx, k, "notifications-nats", "device.inventory.*", "deny", "allow"); err != nil {
				return err
			}
		}
		c.Image = target.Image
		// Exclude the transient flag from all template positions on retries.
		setNotificationEnv(c, legacyAuthEnv, "")
		for i, e := range target.Env {
			if e.Name != receiverSubjectEnv && e.Name != "NATS_SUBJECT_DEVICE_INVENTORY" {
				continue
			}
			setNotificationEnv(c, e.Name, "")
			c.Env = slices.Insert(c.Env, min(i, len(c.Env)), e)
		}
		// This temporary variable is absent from both Helm manifests. The normal
		// three-way upgrade preserves it until all old publishers have stopped.
		setNotificationEnv(c, legacyAuthEnv, "true")
	}
	if !reflect.DeepEqual(before.Spec, receiver.Spec) {
		if err = k.Update(ctx, receiver); err != nil {
			return err
		}
	}
	return waitNotificationRollout(ctx, k, receiver)
}
