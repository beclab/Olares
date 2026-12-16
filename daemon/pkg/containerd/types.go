package containerd

import (
	criruntimev1 "k8s.io/cri-api/pkg/apis/runtime/v1"
)

// DefaultContainerdRootPath is containerd's default data root, used by the
// upgrade disk-space precheck.
const DefaultContainerdRootPath = "/var/lib/containerd"

// Registry is a registry view merged from configured mirrors and locally cached
// images (used by the ListRegistries endpoint).
type Registry struct {
	Name       string   `json:"name"`
	Endpoints  []string `json:"endpoints"`
	ImageCount int      `json:"image_count"`
	ImageSize  uint64   `json:"image_size"`
}

type NodePruneRequest struct {
	Node     string
	Preview  bool
	Revision string
}

type PruneImageResult struct {
	Revision string                `json:"revision,omitempty"`
	Errors   map[string]string     `json:"errors,omitempty"`
	Images   []*criruntimev1.Image `json:"images"`
	Count    int                   `json:"count"`
	Size     uint64                `json:"size"`
}
