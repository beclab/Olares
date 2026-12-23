package network

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
)

// A fresh cluster has no enrollment or approval writers yet. Reading the
// access guard is only necessary once the platform publishes entry hosts.
// A partial inventory cannot change or prune the gateway's current rules.
func (e *executor) entrySources(ctx context.Context, spaces []core.Namespace, nodes []core.Node) ([]string, error) {
	var gateway types.UID
	var enrolled bool
	for _, ns := range spaces {
		if ns.DeletionTimestamp != nil {
			continue
		}
		switch ns.Name {
		case ControlNamespace:
			enrolled = ns.UID == e.Installation && ns.Annotations[access.Group+"/entry-hosts"] != ""
		case "os-gateway":
			gateway = ns.UID
		}
	}
	if !enrolled {
		return nil, nil
	}
	a, err := (access.Registry{Client: e.kube}).Guarded(ctx, e.Installation)
	if err != nil {
		return nil, err
	}
	if gateway == "" || a.Fences["os-gateway"].UID != gateway || a.Writers[access.Executor] != e.Account {
		return nil, fmt.Errorf("unbound gateway network scope")
	}
	return enrolledNodeAddresses(a.EntryHosts, nodes), nil
}

// The L4 proxy runs on the host network. Removed nodes must lose their
// exemption even before the next enrollment is issued.
func enrolledNodeAddresses(hosts []string, nodes []core.Node) []string {
	addresses := sets.New[string]()
	for _, node := range nodes {
		if node.UID == "" || node.DeletionTimestamp != nil {
			continue
		}
		for _, address := range node.Status.Addresses {
			if address.Type == core.NodeInternalIP {
				addresses.Insert(address.Address)
			}
		}
	}
	return sets.List(addresses.Intersection(sets.New(hosts...)))
}

// A scoped Service event does not include the control and gateway namespaces.
func (e *executor) localEntrySources(ctx context.Context, nodes []core.Node) ([]string, error) {
	var spaces []core.Namespace
	for _, name := range []string{ControlNamespace, "os-gateway"} {
		ns, err := e.kube.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		spaces = append(spaces, *ns)
	}
	return e.entrySources(ctx, spaces, nodes)
}
