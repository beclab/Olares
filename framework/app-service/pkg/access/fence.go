package access

import (
	"context"

	"slices"

	core "k8s.io/api/core/v1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
)

// Fence is installed only after writer handoff. The installer enrolls
// exact controller principals and ReplicaSet UIDs, not name prefixes.
type Fence struct {
	UID         types.UID
	Ready, Mesh bool
	Workloads   []ReservedWorkload
}

func (f Fence) reserved(p *core.Pod) (*ReservedWorkload, bool) {
	var match *ReservedWorkload
	for j := range f.Workloads {
		w := &f.Workloads[j]
		same := p.Spec.ServiceAccountName == w.Instance.Account
		selected := len(w.Selector) > 0 && labels.SelectorFromSet(w.Selector).Matches(labels.Set(p.Labels))
		if !same && !selected {
			continue
		}
		if match != nil || !same || !selected || len(w.Selector) == 0 || !w.Instance.complete() || w.Instance.NamespaceUID != f.UID || w.Instance.Namespace != p.Namespace {
			return nil, false
		}
		owner := metav1.GetControllerOf(p)
		if owner == nil || owner.Kind == "ReplicaSet" && !slices.Contains(w.ReplicaSets, owner.UID) {
			return nil, false
		}
		if p.Spec.HostNetwork || len(p.Spec.EphemeralContainers) > 0 || p.Labels["linkerd.io/control-plane-ns"] != "os-mesh" ||
			bypassesProxy(p) && !(w.applicationCaller && applicationPorts(p, 0, 0, 0)) {
			return nil, false
		}
		match = w
	}
	return match, true
}

func (w ReservedWorkload) live(ctx context.Context, r Registry, p *core.Pod) bool {
	i := w.Instance
	sa, err := r.Client.CoreV1().ServiceAccounts(i.Namespace).Get(ctx, i.Account, metav1.GetOptions{})
	if err != nil || sa.UID != i.AccountUID || sa.DeletionTimestamp != nil {
		return false
	}
	ok, err := i.controls(ctx, r.Client, p)
	return ok && err == nil
}
