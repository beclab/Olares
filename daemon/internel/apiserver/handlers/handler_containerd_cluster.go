package handlers

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/beclab/Olares/daemon/pkg/cluster/fanout"
	"github.com/beclab/Olares/daemon/pkg/cluster/inventory"
	"github.com/beclab/Olares/daemon/pkg/containerd"
	"github.com/gofiber/fiber/v2"
)

// Use distinct peer actions so older workers reject both requests instead
// of returning an unversioned preview or ignoring a confirmed revision.
const (
	prunePreviewAction   = "prune-preview"
	pruneConfirmedAction = "prune-confirmed"
)

type nodeRegistryRequest struct {
	Action     string                   `json:"action"`
	Image      string                   `json:"image,omitempty"`
	Registry   string                   `json:"registry,omitempty"`
	Options    *containerd.ProbeOptions `json:"options,omitempty"`
	TargetNode string                   `json:"targetNode,omitempty"`
	Revision   string                   `json:"revision,omitempty"`
}

func (h *Handlers) nodeRegistryAction(c *fiber.Ctx) error {
	var request nodeRegistryRequest
	if err := c.BodyParser(&request); err != nil {
		return h.ErrJSON(c, 400, "invalid node operation")
	}
	var data any
	var err error
	ctx, cancel := context.WithTimeout(c.UserContext(), 50*time.Second)
	defer cancel()
	switch request.Action {
	case "test":
		if request.Options == nil {
			return h.ErrJSON(c, 400, "missing test options")
		}
		data, err = containerd.TestRegistry(ctx, request.Registry, *request.Options)
	case "list":
		data, err = containerd.ListNodeImages(ctx)
	case "delete":
		err = containerd.DeleteNodeImage(ctx, request.Image)
	case prunePreviewAction, pruneConfirmedAction:
		data, err = containerd.PruneNodeImages(ctx, containerd.NodePruneRequest{
			Node:     request.TargetNode,
			Preview:  request.Action == prunePreviewAction,
			Revision: request.Revision,
		})
	case "mirror-status", "reconcile":
		client, e := imageSourceClient()
		if e != nil {
			return h.ErrJSON(c, 503, nodeDirectoryUnavailable)
		}
		data, err = containerd.CheckMirrors(ctx, client, request.Registry, request.Action == "reconcile")
	default:
		return h.ErrJSON(c, 400, "unknown node operation")
	}
	if err != nil {
		return registryConfigError(h, c, err)
	}
	return h.OkJSON(c, "success", data)
}

func collectRegistry(c *fiber.Ctx, request nodeRegistryRequest) ([]fanout.NodeResult, error) {
	mirrors := request.Action == "mirror-status" || request.Action == "reconcile" || request.Action == "test"
	budget := 50 * time.Second
	if mirrors {
		// The existing Settings proxy times out after one minute. Credential
		// validation can already take 15s before the node requests begin.
		budget = 25 * time.Second
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), budget)
	defer cancel()
	nodes, err := listClusterNodes(ctx)
	if err != nil {
		return nil, fiber.NewError(503, nodeDirectoryUnavailable)
	}
	name := request.TargetNode
	targets := make([]fanout.NodeTarget, 0, len(nodes))
	results := make([]fanout.NodeResult, 0, len(nodes))
	for _, node := range nodes {
		if name != "" && node.NodeName != name {
			continue
		}
		target := fanout.NodeTarget{Name: node.NodeName, IP: node.IP, IsSelf: node.IsSelf, IsMaster: node.Role == inventory.RoleMaster}
		if !node.Ready || (node.IP == "" && !node.IsSelf) {
			results = append(results, fanout.NodeResult{Node: target, Status: fanout.StatusUnreachable, Err: "node is not ready or has no internal address"})
			continue
		}
		targets = append(targets, target)
	}
	if name != "" && len(targets)+len(results) == 0 {
		return nil, fiber.NewError(404, "unknown node")
	}
	dispatcher := fanout.Dispatcher{PeerPath: "/containerd/node-action", AuthToken: c.Get(AUTH_HEADER), Timeout: budget}
	results = append(results, dispatcher.Run(ctx, targets, func(fanout.NodeTarget) any { return request })...)
	sort.Slice(results, func(i, j int) bool { return results[i].Node.Name < results[j].Node.Name })
	for i := range results {
		result := &results[i]
		if result.Status != fanout.StatusOK {
			continue
		}
		var envelope struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(result.Data, &envelope) != nil || envelope.Code != 200 || len(envelope.Data) == 0 {
			result.Status = fanout.StatusError
			result.Err = "invalid node response"
			result.Data = nil
			continue
		}
		result.Data = envelope.Data
	}
	return results, nil
}

func (h *Handlers) clusterImage(action string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		image, err := url.PathUnescape(c.Params("image"))
		if err != nil {
			return h.ErrJSON(c, 400, "invalid image reference")
		}
		request := nodeRegistryRequest{Action: action, Image: image, TargetNode: c.Params("node")}
		if action == pruneConfirmedAction {
			var body struct {
				Revision string `json:"revision"`
			}
			if json.Unmarshal(c.Body(), &body) != nil || strings.TrimSpace(body.Revision) == "" {
				return h.ErrJSON(c, 400, "prune revision required")
			}
			request.Revision = body.Revision
		}
		results, err := collectRegistry(c, request)
		if err != nil {
			return registryConfigError(h, c, err)
		}
		if len(results) != 1 {
			return h.ErrJSON(c, 503, nodeDirectoryUnavailable)
		}
		res := results[0]
		switch res.Status {
		case fanout.StatusTimeout:
			return h.ErrJSON(c, 504, "node operation timed out")
		case fanout.StatusUnreachable:
			return h.ErrJSON(c, 503, "node is unreachable")
		case fanout.StatusOK:
			return h.OkJSON(c, "success", res.Data)
		default:
			// Only expose expected application errors such as a pod using the image.
			_, body, ok := strings.Cut(res.Err, ": ")
			var out struct {
				Code    int
				Message string
			}
			if ok && json.Unmarshal([]byte(body), &out) == nil && (out.Code == 409 || out.Code == 404 || out.Code == 400) {
				return h.ErrJSON(c, out.Code, out.Message)
			}
			return h.ErrJSON(c, 502, "node image operation failed")
		}
	}
}
