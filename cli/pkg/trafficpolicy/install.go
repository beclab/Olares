// Package trafficpolicy coordinates the independent network writer rollout.
package trafficpolicy

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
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
	tenants      map[string]types.UID
	upgrade      bool
	replicas     []ReplicaPin
	previous     map[string]map[string]string
	userSpace    string
	uid, account types.UID
	image        string
	owner        types.UID
	sources      map[string]types.UID
	bundle       []byte
	l4           string
	key          types.UID
}

func (r *Rollout) Values() map[string]any { return map[string]any{"image": r.image} }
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
