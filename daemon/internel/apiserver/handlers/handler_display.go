package handlers

import (
	"net/http"

	"github.com/beclab/Olares/daemon/pkg/cluster/clusterop"
	"github.com/beclab/Olares/daemon/pkg/nets"
	"github.com/gofiber/fiber/v2"
	"k8s.io/klog/v2"
)

// GetThunderbolt answers what is plugged into the Thunderbolt port. It is not
// part of /system/ifs, whose readers would offer the link as an address this
// machine can be reached at. Read only.
func (h *Handlers) GetThunderbolt(ctx *fiber.Ctx) error {
	return h.OkJSON(ctx, "", nets.GetThunderboltPort())
}

// latestClusterOperation is what the machine's own display shows about a
// cluster-wide operation. ClusterID is there because the owner signs it: the
// display cannot ask for a signature without knowing what cluster it is in.
type latestClusterOperation struct {
	ClusterID string              `json:"clusterId"`
	Operation *displayedOperation `json:"operation,omitempty"`
}

// displayedOperation leaves out who asked and every message written for a log.
type displayedOperation struct {
	ID        string           `json:"id"`
	Type      clusterop.Type   `json:"type"`
	RequestID string           `json:"requestId"`
	Scope     string           `json:"scope"`
	Status    clusterop.Status `json:"status"`
	Code      string           `json:"code,omitempty"`
	UpdatedAt int64            `json:"updatedAt"`
	Nodes     []displayedNode  `json:"nodes"`
}

type displayedNode struct {
	Name   string               `json:"name"`
	Status clusterop.NodeStatus `json:"status"`
	Code   string               `json:"code,omitempty"`
}

// GetLatestClusterOperation answers what the cluster was last asked to do.
// Read only, and it carries no credential: the record itself holds none.
func (h *Handlers) GetLatestClusterOperation(ctx *fiber.Ctx) error {
	if clusterOperations == nil {
		return h.ErrJSON(ctx, http.StatusServiceUnavailable, orchestratorUnavailable)
	}
	id, err := clusterIDOf(ctx.Context())
	if err != nil {
		klog.V(4).Info("read cluster id error, ", err)
		return h.ErrJSON(ctx, http.StatusServiceUnavailable, "cannot tell which cluster this is")
	}
	res := latestClusterOperation{ClusterID: id}
	if op, ok := clusterOperations.Latest(); ok {
		shown := &displayedOperation{
			ID: op.ID, Type: op.Type, RequestID: op.RequestID, Scope: op.Scope,
			Status: op.Status, Code: op.Code, UpdatedAt: op.UpdatedAt.UnixMilli(),
			Nodes: []displayedNode{},
		}
		for _, n := range op.Nodes {
			shown.Nodes = append(shown.Nodes, displayedNode{Name: n.NodeName, Status: n.Status, Code: n.Code})
		}
		res.Operation = shown
	}
	return h.OkJSON(ctx, "", res)
}
