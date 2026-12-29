package terminus

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	Namespace         = "os-app-access"
	Name              = "olares-traffic-policy-controller"
	Chart             = "traffic-policy-controller"
	installation      = "access.olares.io/network-installation"
	defaultAccessMode = "automatic"
	executorUID       = "access.olares.io/executor-uid"
)

// Rollout retains verified install identities only for the duration of this pipeline.
type Rollout struct {
	guarded      bool
	required     map[string]string
	projection   string
	activated    bool
	wizard       *Bootstrap
	tenants      map[string]types.UID
	workloads    map[string]types.UID
	upgrade      bool
	userSpace    string
	uid, account types.UID
	image        string
	owner        types.UID
	sources      map[string]types.UID
	l4           string
	key          types.UID
}

func (r *Rollout) Values() map[string]any {
	values := map[string]any{"image": r.image, "accessMode": defaultAccessMode, "entryNamespaces": r.EntryNamespaces()}
	identities := map[string]any{}
	for name, id := range r.sources {
		identities[name] = string(id)
	}
	values["namespaceUIDs"] = identities
	if r.wizard != nil {
		values["wizard"] = map[string]any{"namespace": r.userSpace, "node": r.wizard.Node, "pin": r.wizard.Pin}
	}
	return values
}

func CheckPrerequisites(ctx context.Context, k kubernetes.Interface) error {
	ready := false
	for _, agent := range []struct{ namespace, name string }{
		{"kube-system", "calico-node"}, {"calico-system", "calico-node"},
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
		return fmt.Errorf("no ready Calico policy agent")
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
	return waitReady(ctx, 5*time.Minute, "network prerequisites", func(ctx context.Context) error { return CheckPrerequisites(ctx, k) })
}

func waitReady(ctx context.Context, timeout time.Duration, what string, check func(context.Context) error) error {
	var last error
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		last = check(ctx)
		if apierrors.IsForbidden(last) || apierrors.IsUnauthorized(last) || apierrors.IsInvalid(last) || apierrors.IsBadRequest(last) {
			return false, last
		}
		return last == nil, nil
	})
	if err != nil {
		if last != nil && ctx.Err() == nil && err == context.DeadlineExceeded {
			return fmt.Errorf("%s: %w: %w", what, last, err)
		}
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func Prepare(ctx context.Context, k kubernetes.Interface, image string) (*Rollout, error) {
	if image == "" {
		return nil, fmt.Errorf("missing controller image")
	}
	r := &Rollout{image: image}
	ns, sa, err := bootstrap(ctx, k)
	if err != nil {
		return nil, err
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

	r.uid, r.account = ns.UID, sa.UID
	return r, nil
}

func (r *Rollout) ProxyImage() (string, error) {
	if !r.upgrade || r.l4 == "" {
		return "", fmt.Errorf("missing verified proxy image")
	}
	return r.l4, nil
}

func (r *Rollout) EntryNamespaces() []string {
	if len(r.tenants) == 0 {
		return []string{r.userSpace}
	}
	return slices.Sorted(maps.Keys(r.tenants))
}
