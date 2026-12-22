// Package trafficpolicy coordinates the independent network writer rollout.
// System Helm releases publish their original policies independently.
package trafficpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	Namespace    = "os-app-access"
	Name         = "olares-traffic-policy-controller"
	Chart        = "traffic-policy-controller"
	installation = "access.olares.io/network-installation"
	executorUID  = "access.olares.io/executor-uid"
)

var imageDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type Rollout struct {
	uid, account, receiptUID          types.UID
	revision, image, installer        string
	previousRevision, wizardNamespace string
	framework                         bool
}

func (r *Rollout) Values() map[string]any {
	values := map[string]any{"helmInstaller": r.installer}
	if r.wizardNamespace != "" {
		values["wizardNamespace"] = r.wizardNamespace
	}
	return values
}

// NextHelmVersion identifies the release to wait for, including retries after
// failed upgrades. A later concurrent release must not satisfy this attempt.
func NextHelmVersion(releases *storage.Storage) (int, error) {
	last, err := releases.Last(Chart)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return 1, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read traffic release history: %w", err)
	}
	return last.Version + 1, nil
}

// Complete is called only after BOTH system releases succeeded. This marker
// distinguishes a removed grant from an interrupted upgrade or accidental
// deletion.
func (r *Rollout) Complete(ctx context.Context, k kubernetes.Interface) error {
	if r.revision == "" || r.receiptUID == "" {
		return fmt.Errorf("missing traffic rollout receipt")
	}
	patch, err := json.Marshal([]map[string]string{
		{"op": "test", "path": "/metadata/uid", "value": string(r.receiptUID)},
		{"op": "test", "path": "/metadata/annotations/access.olares.io~1network-installation", "value": string(r.uid)},
		{"op": "test", "path": "/metadata/annotations/revision", "value": r.revision},
		{"op": "add", "path": "/metadata/annotations/access.olares.io~1helm-complete", "value": r.revision},
	})
	if err != nil {
		return err
	}
	_, err = k.CoreV1().ConfigMaps(Namespace).Patch(ctx, "traffic-policy-status", types.JSONPatchType, patch, meta.PatchOptions{})
	return err
}

// Readiness is a prerequisite for handing over network objects. This check
// does not substitute for end-to-end allow and deny probes on the target CNI.
func CheckPrerequisites(ctx context.Context, k kubernetes.Interface) error {
	ready := false
	for _, agent := range []struct{ namespace, name string }{
		{"kube-system", "calico-node"}, {"calico-system", "calico-node"}, {"kube-system", "cilium"},
	} {
		d, err := k.AppsV1().DaemonSets(agent.namespace).Get(ctx, agent.name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if d.DeletionTimestamp == nil && d.Status.ObservedGeneration == d.Generation && d.Status.DesiredNumberScheduled > 0 && d.Status.NumberReady == d.Status.DesiredNumberScheduled {
			ready = true
			break
		}
	}
	if !ready {
		return fmt.Errorf("no ready Calico or Cilium policy agent")
	}
	dns, err := k.AppsV1().Deployments("kube-system").Get(ctx, "coredns", meta.GetOptions{})
	if err != nil {
		return err
	}
	if dns.DeletionTimestamp != nil || dns.Status.AvailableReplicas < 1 {
		return fmt.Errorf("CoreDNS unavailable")
	}
	return nil
}

func WaitPrerequisites(ctx context.Context, k kubernetes.Interface) error {
	var last error
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		last = CheckPrerequisites(ctx, k)
		return last == nil, nil
	})
	if err != nil {
		return fmt.Errorf("network prerequisites (%v): %w", last, err)
	}
	return nil
}

func Prepare(ctx context.Context, k kubernetes.Interface, image string) (*Rollout, error) {
	if !strings.HasPrefix(image, "beclab/app-service@") || !imageDigest.MatchString(strings.TrimPrefix(image, "beclab/app-service@")) {
		return nil, fmt.Errorf("unverified network image")
	}
	r := &Rollout{image: image}
	ns, sa, err := bootstrap(ctx, k)
	if err != nil {
		return nil, err
	}
	d, err := k.AppsV1().Deployments(Namespace).Get(ctx, Name, meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, err
	}
	if err == nil {
		if !ownsDeployment(d, ns.UID) || d.Status.Replicas > 1 || len(d.Spec.Template.Spec.Containers) != 1 {
			return nil, fmt.Errorf("existing executor must be handed over first")
		}
		env := executorEnv(d)
		if env["EXECUTOR_UID"] != string(sa.UID) {
			return nil, fmt.Errorf("existing executor account was replaced")
		}
		r.previousRevision = env["RELEASE_REVISION"]
		r.wizardNamespace = env["WIZARD_NAMESPACE"]
	}
	// Bind the narrow Helm exception to the installer, not to labels that
	// another writer can set. Certificate authentication may omit the UID.
	review, err := k.AuthenticationV1().SelfSubjectReviews().Create(ctx, &auth.SelfSubjectReview{}, meta.CreateOptions{})
	if err != nil {
		return nil, err
	}
	user := review.Status.UserInfo
	if user.Username == "" || user.Username == "system:anonymous" {
		return nil, fmt.Errorf("missing Helm installer identity")
	}
	// Pin the account once on the independently owned namespace. The chart
	// checks it before granting access, even if the account changes after bootstrap.
	if pin, ok := ns.Annotations[executorUID]; !ok {
		ns.Annotations[executorUID] = string(sa.UID)
		if _, err := k.CoreV1().Namespaces().Update(ctx, ns, meta.UpdateOptions{}); err != nil {
			return nil, fmt.Errorf("bind traffic executor: %w", err)
		}
	} else if pin != string(sa.UID) {
		return nil, fmt.Errorf("traffic executor account was replaced")
	}
	r.installer = user.Username + "|" + user.UID
	r.uid, r.account = ns.UID, sa.UID
	return r, nil
}

func ownsDeployment(d *apps.Deployment, uid types.UID) bool {
	return d.Annotations[installation] == string(uid) && d.Annotations["meta.helm.sh/release-name"] == Chart &&
		d.Annotations["meta.helm.sh/release-namespace"] == Namespace && d.Spec.Template.Spec.ServiceAccountName == Name &&
		d.DeletionTimestamp == nil && d.Spec.Replicas != nil && *d.Spec.Replicas == 1 && d.Spec.Strategy.Type == apps.RecreateDeploymentStrategyType
}

// Wait for the exact Recreate rollout. Only the controller can determine
// whether the system policy baseline has been reconciled and read back.
func (r *Rollout) ready(ctx context.Context, k kubernetes.Interface) error {
	d, err := k.AppsV1().Deployments(Namespace).Get(ctx, Name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if !ownsDeployment(d, r.uid) || d.Status.ObservedGeneration != d.Generation || d.Status.ReadyReplicas != 1 || d.Status.AvailableReplicas != 1 || d.Status.UpdatedReplicas != 1 || d.Status.Replicas != 1 || len(d.Spec.Template.Spec.Containers) != 1 {
		return fmt.Errorf("executor deployment not ready")
	}
	c := d.Spec.Template.Spec.Containers[0]
	env := executorEnv(d)
	if r.revision == "" || c.Image != r.image || !slices.Equal(c.Command, []string{"/traffic-policy-controller"}) || len(c.Args) > 0 ||
		env["EXECUTOR_UID"] != string(r.account) || env["TRAFFIC_INSTALLATION_UID"] != string(r.uid) ||
		env["RELEASE_REVISION"] != r.revision || env["HELM_INSTALLER"] != r.installer {
		return fmt.Errorf("stale executor deployment")
	}
	probe := c.ReadinessProbe
	if probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/readyz" || probe.HTTPGet.Port != intstr.FromInt32(8081) || probe.HTTPGet.Host != "" {
		return fmt.Errorf("missing traffic policy readiness probe")
	}
	return nil
}

func executorEnv(d *apps.Deployment) map[string]string {
	env := map[string]string{}
	for _, v := range d.Spec.Template.Spec.Containers[0].Env {
		env[v.Name] = v.Value
	}
	return env
}

// The receipt UID distinguishes reinstalls that reuse a Helm revision.
func (r *Rollout) Wait(ctx context.Context, k kubernetes.Interface, version int) error {
	cm, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, "traffic-policy-status", meta.GetOptions{})
	if err != nil {
		return fmt.Errorf("read traffic receipt: %w", err)
	}
	a := cm.Annotations
	rev := strconv.Itoa(version)
	if cm.DeletionTimestamp != nil || cm.UID == "" || a[installation] != string(r.uid) ||
		a["meta.helm.sh/release-name"] != Chart || a["meta.helm.sh/release-namespace"] != Namespace ||
		version < 1 || a["revision"] != rev ||
		rev == r.previousRevision || a["access.olares.io/helm-complete"] == rev {
		return fmt.Errorf("invalid or stale traffic receipt")
	}
	pending := *r
	pending.revision = rev
	var reason error
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		reason = pending.ready(ctx, k)
		return reason == nil, nil
	})
	if err != nil {
		return fmt.Errorf("network rollout (%v): %w", reason, err)
	}
	r.revision, r.receiptUID = rev, cm.UID
	return nil
}
