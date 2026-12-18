// Package trafficpolicy coordinates the independent network writer rollout.
// System Helm releases publish their original policies independently.
package trafficpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/manifest"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	Namespace    = "os-app-access"
	Name         = "olares-traffic-policy-controller"
	Chart        = "traffic-policy-controller"
	installation = "access.olares.io/network-installation"
)

var imageDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// The release manifest identifies the image. Its archive checksums are not
// OCI digests, so pin the exact preloaded containerd image on this platform.
func ResolveImage(items manifest.InstallationManifest, images string) (string, error) {
	ref, err := releaseReference(items, "beclab/app-service", false)
	if err != nil {
		return "", err
	}
	return resolveReleaseImage(ref, images, "beclab/app-service")
}

func releaseReference(items manifest.InstallationManifest, repo string, mesh bool) (string, error) {
	var tag string
	for _, item := range items {
		if item == nil {
			return "", fmt.Errorf("invalid image manifest entry")
		}
		ref := strings.TrimPrefix(item.ImageName, "docker.io/")
		if !strings.HasPrefix(ref, repo+":") && !strings.HasPrefix(ref, repo+"@") {
			continue
		}
		if tag != "" && tag != ref {
			return "", fmt.Errorf("ambiguous %s release", strings.TrimPrefix(repo, "beclab/"))
		}
		if mesh && (strings.TrimSpace(item.URL.AMD64.Checksum) == "" || strings.TrimSpace(item.URL.ARM64.Checksum) == "") {
			return "", fmt.Errorf("missing Mesh archive checksum for %s", repo)
		}
		tag = ref
	}
	if tag == "" || tag == repo+":latest" || tag == repo+":" {
		return "", fmt.Errorf("missing versioned %s release", strings.TrimPrefix(repo, "beclab/"))
	}
	return tag, nil
}

func resolveReleaseImage(tag, images, repo string) (string, error) {
	pinned := strings.TrimPrefix(tag, repo+"@")
	if pinned != tag && !imageDigest.MatchString(pinned) {
		return "", fmt.Errorf("invalid image reference for %s", repo)
	}
	var digest string
	for _, line := range strings.Split(images, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || strings.TrimPrefix(fields[0], "docker.io/") != tag {
			continue
		}
		if !imageDigest.MatchString(fields[2]) || digest != "" && digest != fields[2] || pinned != tag && pinned != fields[2] {
			return "", fmt.Errorf("ambiguous image digest for %s", tag)
		}
		digest = fields[2]
	}
	if digest == "" {
		return "", fmt.Errorf("release image %s is not preloaded", tag)
	}
	return repo + "@" + digest, nil
}

type Rollout struct {
	uid, account               types.UID
	revision, image, installer string
	framework, platform        map[string]any
}

func (r *Rollout) Values() map[string]any {
	return map[string]any{
		"installationUID": string(r.uid), "accountUID": string(r.account),
		"revision": r.revision, "image": r.image, "helmInstaller": r.installer,
	}
}

// Complete is called only after BOTH system releases succeeded. This marker
// distinguishes a removed grant from an interrupted upgrade or accidental
// deletion. No chart or NetworkPolicy is read by the installer.
func (r *Rollout) Complete(ctx context.Context, k kubernetes.Interface) error {
	patch, err := json.Marshal([]map[string]string{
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
	r := &Rollout{revision: string(uuid.NewUUID()), image: image}
	ns, sa, err := bootstrap(ctx, k)
	if err != nil {
		return nil, err
	}
	d, err := k.AppsV1().Deployments(Namespace).Get(ctx, Name, meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, err
	}
	if err == nil && (!ownsDeployment(d, ns.UID) || d.Status.Replicas > 1) {
		return nil, fmt.Errorf("existing executor must be handed over first")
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
	env := map[string]string{}
	for _, v := range c.Env {
		env[v.Name] = v.Value
	}
	if c.Image != r.image || !slices.Equal(c.Command, []string{"/traffic-policy-controller"}) || len(c.Args) > 0 ||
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

func (r *Rollout) Wait(ctx context.Context, k kubernetes.Interface) error {
	var reason error
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		reason = r.ready(ctx, k)
		return reason == nil, nil
	})
	if err != nil {
		return fmt.Errorf("network rollout (%v): %w", reason, err)
	}
	return nil
}
