package terminus

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/chart"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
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

// Rollout retains verified install identities only for the duration of this pipeline.
type Rollout struct {
	guarded bool
	installValues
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
	values := map[string]any{"image": r.image, "accessMode": r.AccessMode, "entryNamespaces": r.EntryNamespaces()}
	identities := map[string]any{}
	for name, id := range r.sources {
		identities[name] = string(id)
	}
	values["namespaceUIDs"] = identities
	owners := map[string]any{}
	for name, owner := range r.entryOwners() {
		owners[name] = string(owner)
	}
	values["ownerUIDs"] = owners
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

// Only the packaged chart supplies installation defaults. Keep installer
// credentials outside TPC and grant only the fixed, namespace-local roles.
type platformGrant struct {
	Peer, MeshWriter bool
}

type installValues struct {
	RequiredPolicies   map[string]string
	AccessMode         string
	PlatformNamespaces map[string]platformGrant
	System             struct {
		TrafficMiddleware bool
		Traffic           map[string]any
	}
}

func installationValues(ch *chart.Chart) (installValues, error) {
	var v installValues
	if ch == nil || ch.Metadata == nil {
		return v, fmt.Errorf("missing traffic chart")
	}
	raw, err := json.Marshal(ch.Values)
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(raw, &v); err != nil {
		return v, err
	}
	if (v.AccessMode != "automatic" && v.AccessMode != "manual") || len(v.RequiredPolicies) == 0 || len(v.PlatformNamespaces) == 0 || len(v.System.Traffic) == 0 {
		return v, fmt.Errorf("invalid traffic installation defaults")
	}
	for name, g := range v.PlatformNamespaces {
		if !strings.HasPrefix(name, "os-") || len(validation.IsDNS1123Label(name)) != 0 || name == Namespace || name == "os-gpu" || !g.Peer && !g.MeshWriter {
			return v, fmt.Errorf("invalid platform grant %q", name)
		}
	}
	for name, scope := range v.RequiredPolicies {
		_, platform := v.PlatformNamespaces[scope]
		if name == "" || !(platform || scope == "tenant" || scope == "wizard") {
			return v, fmt.Errorf("invalid access prerequisite %q", name)
		}
	}
	return v, nil
}

func Prepare(ctx context.Context, k kubernetes.Interface, ch *chart.Chart) (*Rollout, error) {
	settings, err := installationValues(ch)
	if err != nil {
		return nil, err
	}
	image := controllerImage(ch.Metadata.Annotations, ch.Metadata.AppVersion)
	if image == "" {
		return nil, fmt.Errorf("missing controller image")
	}
	r := &Rollout{image: image, installValues: settings}
	ns, sa, err := bootstrap(ctx, k, settings.AccessMode)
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

func (r *Rollout) entryOwners() map[string]types.UID {
	if len(r.tenants) != 0 {
		return r.tenants
	}
	return map[string]types.UID{r.userSpace: r.owner}
}

func (r *Rollout) EntryNamespaces() []string {
	return slices.Sorted(maps.Keys(r.entryOwners()))
}
