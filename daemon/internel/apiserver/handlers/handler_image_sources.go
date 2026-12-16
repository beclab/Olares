package handlers

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cluster/fanout"
	"github.com/beclab/Olares/daemon/pkg/containerd"
	"github.com/beclab/Olares/daemon/pkg/utils"
	"github.com/gofiber/fiber/v2"
	"k8s.io/klog/v2"
)

var imageSourceClient = utils.GetKubeClient
var knownImageSource = containerd.KnownRegistry

type mirrorNode struct {
	Name   string            `json:"name"`
	Master bool              `json:"master"`
	Error  string            `json:"error,omitempty"`
	Issues map[string]string `json:"issues"`
}
type mirrorResponse struct {
	config         *containerd.RegistryConfig
	Nodes          []mirrorNode `json:"nodes"`
	Failed         int          `json:"failedNodes"`
	PendingDeletes []string     `json:"pendingDeletes"`
}

// Each node compares the rendered configuration, including credentials, locally.
func summarizeMirrors(d containerd.MirrorDesired, results []fanout.NodeResult, only string) mirrorResponse {
	out := mirrorResponse{config: d.Configs[only], Nodes: []mirrorNode{}, PendingDeletes: []string{}}
	for _, r := range results {
		var state containerd.MirrorNodeStatus
		n := mirrorNode{Name: r.Node.Name, Master: r.Node.IsMaster, Issues: map[string]string{}}
		switch {
		case r.Status != fanout.StatusOK:
			n.Error = string(r.Status)
		case json.Unmarshal(r.Data, &state) != nil:
			n.Error = "error"
		default:
			for name, reason := range state.Errors {
				if only != "" && name != only {
					continue
				}
				n.Issues[name] = reason
			}
			if state.Revision != d.Revision {
				for _, group := range [][]string{d.Active, d.Deleted} {
					for _, name := range group {
						if only == "" || name == only {
							n.Issues[name] = "pending"
						}
					}
				}
			}
		}
		out.Nodes = append(out.Nodes, n)
		if n.Error != "" || len(n.Issues) > 0 {
			out.Failed++
		}
	}
	for _, name := range d.Deleted {
		if only != "" && only != name {
			continue
		}
		for _, n := range out.Nodes {
			pending, tracked := d.Pending[name]
			if (n.Error != "" && (!tracked || slices.Contains(pending, n.Name))) || n.Issues[name] != "" {
				out.PendingDeletes = append(out.PendingDeletes, name)
				break
			}
		}
	}
	return out
}

// A node can finish deleting its hosts file in the background without a manual retry.
// Remember that observation so its next outage cannot revive a completed delete.
func deletionUpdates(d containerd.MirrorDesired, nodes []mirrorNode, req nodeRegistryRequest) map[string][]string {
	changes := make(map[string][]string)
	for _, name := range d.Deleted {
		if req.Registry != "" && req.Registry != name {
			continue
		}
		old, tracked := d.Pending[name]
		if !tracked && req.TargetNode != "" {
			continue // A single-node result cannot establish the full pending set.
		}
		pending := slices.Clone(old)
		for _, n := range nodes {
			if n.Error != "" && tracked {
				continue // No new observation for this node.
			}
			i := slices.Index(pending, n.Name)
			if n.Error != "" || n.Issues[name] != "" {
				if i < 0 {
					pending = append(pending, n.Name)
				}
			} else if i >= 0 {
				pending = slices.Delete(pending, i, i+1)
			}
		}
		if !tracked || !slices.Equal(old, pending) {
			changes[name] = pending
		}
	}
	return changes
}

func mirrorResults(c *fiber.Ctx, req nodeRegistryRequest) (mirrorResponse, error) {
	client, err := imageSourceClient()
	if err != nil {
		return mirrorResponse{}, fiber.NewError(503, nodeDirectoryUnavailable)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 5*time.Second)
	defer cancel()
	d, err := containerd.DesiredMirrors(ctx, client)
	if err != nil {
		return mirrorResponse{}, fiber.NewError(503, "cannot read image source configuration")
	}
	if req.Action == "reconcile" && req.Registry != "" && !slices.Contains(d.Active, req.Registry) && !slices.Contains(d.Deleted, req.Registry) {
		return mirrorResponse{}, fiber.NewError(404, "unknown cluster image source")
	}
	results, err := collectRegistry(c, req)
	if err != nil {
		return mirrorResponse{}, err
	}
	out := summarizeMirrors(d, results, req.Registry)
	if changes := deletionUpdates(d, out.Nodes, req); len(changes) > 0 {
		ack, stop := context.WithTimeout(c.UserContext(), 3*time.Second)
		defer stop()
		// An acknowledgement failure leaves the deletion pending. The actual
		// delete was already committed and can be retried idempotently.
		if err := containerd.AcknowledgeDeletions(ack, client, d.Revision, changes); err != nil {
			klog.Warning("Unable to record image source deletion acknowledgement")
		}
	}
	return out, nil
}

func (h *Handlers) registrySync(c *fiber.Ctx) error {
	out, err := mirrorResults(c, nodeRegistryRequest{Action: "mirror-status"})
	if err != nil {
		return registryConfigError(h, c, err)
	}
	return h.OkJSON(c, "success", out)
}

func (h *Handlers) retryImageSource(c *fiber.Ctx) error {
	registry, err := containerd.RequestRegistryName(c)
	if err != nil {
		return registryConfigError(h, c, err)
	}
	var body struct {
		Node string `json:"nodeName"`
	}
	if json.Unmarshal(c.Body(), &body) != nil || body.Node == "" {
		return h.ErrJSON(c, 400, "nodeName is required")
	}
	out, err := mirrorResults(c, nodeRegistryRequest{Action: "reconcile", Registry: registry, TargetNode: body.Node})
	if err != nil {
		return registryConfigError(h, c, err)
	}
	if len(out.Nodes) != 1 {
		return h.ErrJSON(c, 503, nodeDirectoryUnavailable)
	}
	node := out.Nodes[0]
	var issue any
	if node.Error != "" {
		issue = node.Error
	} else if v, ok := node.Issues[registry]; ok {
		issue = v
	}
	return h.OkJSON(c, "success", fiber.Map{"issue": issue})
}

type probeNode struct {
	Name    string                   `json:"node_name"`
	Results []containerd.ProbeResult `json:"results"`
	Error   *string                  `json:"node_error"`
}

func (h *Handlers) testRegistryConnection(c *fiber.Ctx) error {
	registry, err := containerd.RequestRegistryName(c)
	if err != nil {
		return registryConfigError(h, c, err)
	}
	options, err := containerd.ParseProbeOptions(c.Body())
	if err != nil {
		return registryConfigError(h, c, err)
	}
	if err = knownImageSource(c.UserContext(), registry); err != nil {
		return registryConfigError(h, c, err)
	}
	results, err := collectRegistry(c, nodeRegistryRequest{Action: "test", Registry: registry, Options: &options})
	if err != nil {
		return registryConfigError(h, c, err)
	}
	nodes := make([]probeNode, 0, len(results))
	for _, r := range results {
		node := probeNode{Name: r.Node.Name, Results: []containerd.ProbeResult{}}
		if r.Status != fanout.StatusOK {
			reason := string(r.Status)
			node.Error = &reason
		} else if json.Unmarshal(r.Data, &node.Results) != nil || node.Results == nil {
			reason := "invalid_response"
			node.Error = &reason
			node.Results = []containerd.ProbeResult{}
		}
		nodes = append(nodes, node)
	}
	return h.OkJSON(c, "success", fiber.Map{"registry": registry, "nodes": nodes})
}
