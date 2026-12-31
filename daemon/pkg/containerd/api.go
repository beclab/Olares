package containerd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/imageref"
	"github.com/beclab/Olares/daemon/pkg/utils"
	"github.com/distribution/reference"
	"github.com/gofiber/fiber/v2"
	"k8s.io/apimachinery/pkg/util/sets"
	criapi "k8s.io/cri-api/pkg/apis"
	criruntimev1 "k8s.io/cri-api/pkg/apis/runtime/v1"
)

// The master selects a node. CRI calls always operate on the local runtime.

var (
	ParamImageName = "image"
)

func ListImages(ctx *fiber.Ctx, registry string) ([]*criruntimev1.Image, error) {
	criImageService, err := NewCRIImageService()
	if err != nil {
		return nil, fmt.Errorf("create CRI image service failed: %v", err)
	}
	images, err := criImageService.ListImages(ctx.Context(), &criruntimev1.ImageFilter{})
	if err != nil {
		return nil, err
	}
	if registry == "" {
		return images, nil
	}
	var filteredImages []*criruntimev1.Image
	for _, image := range images {
		if slices.Contains(imageRegistries(image), registry) {
			filteredImages = append(filteredImages, image)
		}
	}
	return filteredImages, nil
}

// InUse covers workload templates and all CRI containers. Pods lists only running consumers.
type NodeImage struct {
	*criruntimev1.Image
	Registries       []string  `json:"registries"`
	OlaresRegistries []string  `json:"olares_registries"`
	CachedAt         time.Time `json:"cached_at,omitzero"`
	InUse            bool      `json:"in_use"`
	Pods             []string  `json:"pods"`
	Protected        bool      `json:"protected"`
}

type nodeImageServices struct {
	images    criapi.ImageManagerService
	runtime   criapi.RuntimeService
	workloads sets.Set[string]
}

// Each request takes a fresh cluster-wide snapshot, including confirmation
// after a preview. Never do a full cluster scan per image in a bulk prune.
func openNodeImages(ctx context.Context) (*nodeImageServices, error) {
	client, err := utils.GetKubeClient()
	if err != nil {
		return nil, err
	}
	workloads, err := workloadImageRefs(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("check workload image references: %w", err)
	}
	images, err := NewCRIImageService()
	if err != nil {
		return nil, err
	}
	runtime, err := NewCRIRuntimeService()
	if err != nil {
		return nil, err
	}
	return &nodeImageServices{images: images, runtime: runtime, workloads: workloads}, nil
}

// A key is present for every referenced image, even if no running pod can
// be identified. Stopped containers still block removal.
func imageUsage(containers []*criruntimev1.Container) map[string][]string {
	usage := make(map[string][]string)
	for _, c := range containers {
		ns, name := c.Labels["io.kubernetes.pod.namespace"], c.Labels["io.kubernetes.pod.name"]
		pod := ""
		if c.State == criruntimev1.ContainerState_CONTAINER_RUNNING && ns != "" && name != "" {
			pod = ns + "/" + name
		}
		for _, ref := range []string{c.ImageId, c.ImageRef, c.GetImage().GetImage()} {
			if ref == "" {
				continue
			}
			pods := usage[ref]
			if pod != "" && !slices.Contains(pods, pod) {
				pods = append(pods, pod)
			}
			usage[ref] = pods
		}
	}
	return usage
}

// A single CRI image can have names in multiple registries. Use the
// Distribution parser so alpine and team/app both resolve to docker.io.
func imageRegistries(image *criruntimev1.Image) []string {
	registries := []string{}
	for _, refs := range [][]string{image.RepoTags, image.RepoDigests} {
		for _, ref := range refs {
			name, err := reference.ParseNormalizedNamed(ref)
			if err != nil {
				continue
			}
			host := reference.Domain(name)
			if !slices.Contains(registries, host) {
				registries = append(registries, host)
			}
		}
	}
	sort.Strings(registries)
	return registries
}

func (s *nodeImageServices) nodeImage(image *criruntimev1.Image, usage map[string][]string) NodeImage {
	refs := imageref.LocalKeys(image.Id, image.RepoTags, image.RepoDigests)
	view := NodeImage{
		Image: image, Registries: imageRegistries(image), Pods: []string{},
		Protected: image.Pinned || imageref.IsSandbox(image.RepoTags),
		InUse:     s.workloads.HasAny(refs...),
	}
	for _, ref := range refs {
		pods, referenced := usage[ref]
		view.InUse = view.InUse || referenced
		for _, pod := range pods {
			if !slices.Contains(view.Pods, pod) {
				view.Pods = append(view.Pods, pod)
			}
		}
	}
	sort.Strings(view.Pods)
	return view
}

func (s *nodeImageServices) inventory(ctx context.Context) ([]NodeImage, error) {
	images, err := s.images.ListImages(ctx, &criruntimev1.ImageFilter{})
	if err != nil {
		return nil, err
	}
	containers, err := s.runtime.ListContainers(ctx, &criruntimev1.ContainerFilter{})
	if err != nil {
		return nil, err
	}
	usage := imageUsage(containers)
	views := make([]NodeImage, 0, len(images))
	for _, img := range images {
		views = append(views, s.nodeImage(img, usage))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Id < views[j].Id })
	return views, nil
}

func ListNodeImages(ctx context.Context) ([]NodeImage, error) {
	s, err := openNodeImages(ctx)
	if err != nil {
		return nil, err
	}
	views, err := s.inventory(ctx)
	if err != nil {
		return nil, err
	}
	client, err := NewClient()
	if err != nil {
		return nil, err
	}
	defer client.Close()
	records, err := client.ImageService().List(ctx)
	if err != nil {
		return nil, err
	}
	// This is when the runtime first cached the image locally, including
	// offline imports. The OCI config's creation date is the build time.
	created := make(map[string]time.Time, len(records))
	for _, record := range records {
		created[record.Name] = record.CreatedAt
	}
	aliases := map[string]bool{}
	for i := range views {
		image := &views[i]
		for _, refs := range [][]string{{image.Id}, image.RepoTags, image.RepoDigests} {
			for _, ref := range refs {
				if t := created[ref]; !t.IsZero() && (image.CachedAt.IsZero() || t.Before(image.CachedAt)) {
					image.CachedAt = t
				}
			}
		}
		image.OlaresRegistries = []string{}
		for _, registry := range image.Registries {
			managed, seen := aliases[registry]
			if !seen {
				data, err := readZotHostsFile(registryHostsPath(registry))
				managed = err == nil && bytes.HasPrefix(data, []byte(zotHostsMarker))
				aliases[registry] = managed
			}
			if managed {
				image.OlaresRegistries = append(image.OlaresRegistries, registry)
			}
		}
	}
	return views, nil
}

func (s *nodeImageServices) remove(ctx context.Context, ref string) error {
	spec := &criruntimev1.ImageSpec{Image: ref}
	status, err := s.images.ImageStatus(ctx, spec, false)
	if err != nil {
		return err
	}
	if status.GetImage() == nil {
		return fiber.NewError(404, "image not found")
	}
	containers, err := s.runtime.ListContainers(ctx, &criruntimev1.ContainerFilter{})
	if err != nil {
		return err
	}
	img := s.nodeImage(status.Image, imageUsage(containers))
	if img.Protected {
		return fiber.NewError(409, "image is pinned or required by the runtime")
	}
	if img.InUse {
		if len(img.Pods) == 0 {
			return fiber.NewError(409, "image is still referenced by a workload or container")
		}
		return fiber.NewError(409, "image is used by: "+strings.Join(img.Pods, ", "))
	}
	return s.images.RemoveImage(ctx, &criruntimev1.ImageSpec{Image: img.Id})
}

func DeleteNodeImage(ctx context.Context, ref string) error {
	s, err := openNodeImages(ctx)
	if err != nil {
		return err
	}
	if ref == "" {
		return fiber.NewError(400, "image reference required")
	}
	return s.remove(ctx, ref)
}

func DeleteImage(ctx *fiber.Ctx) error {
	return DeleteNodeImage(ctx.UserContext(), ctx.Params(ParamImageName))
}

func PruneImages(ctx *fiber.Ctx) (*PruneImageResult, error) {
	// Only the legacy local endpoint permits pruning without a preview.
	return pruneImages(ctx.UserContext(), nil)
}

func PruneNodeImages(ctx context.Context, req NodePruneRequest) (*PruneImageResult, error) {
	if req.Node == "" {
		return nil, fiber.NewError(400, "target node required")
	}
	if !req.Preview && strings.TrimSpace(req.Revision) == "" {
		return nil, fiber.NewError(400, "prune revision required")
	}
	return pruneImages(ctx, &req)
}

func pruneImages(ctx context.Context, req *NodePruneRequest) (*PruneImageResult, error) {
	s, err := openNodeImages(ctx)
	if err != nil {
		return nil, err
	}
	return s.prune(ctx, req)
}

// inventory sorts images by ID. Filtering preserves that order, so CRI list
// order and metadata changes do not invalidate a preview.
func pruneRevision(node string, candidates []NodeImage) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", node)
	for _, img := range candidates {
		fmt.Fprintf(h, "%s\x00", img.Id)
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}

func (s *nodeImageServices) prune(ctx context.Context, req *NodePruneRequest) (*PruneImageResult, error) {
	views, err := s.inventory(ctx)
	if err != nil {
		return nil, err
	}
	candidates := slices.DeleteFunc(views, func(img NodeImage) bool { return img.Protected || img.InUse })
	res := &PruneImageResult{Images: []*criruntimev1.Image{}}
	preview := req != nil && req.Preview
	if req != nil {
		revision := pruneRevision(req.Node, candidates)
		if preview {
			res.Revision = revision
		} else if req.Revision != revision {
			return nil, fiber.NewError(409, "prune candidates changed, please preview again")
		}
	}
	// Never expand the validated set. remove rechecks each candidate for
	// current aliases, container references and runtime protection.
	for _, img := range candidates {
		if !preview {
			if err := s.remove(ctx, img.Id); err != nil {
				if res.Errors == nil {
					res.Errors = map[string]string{}
				}
				res.Errors[img.Id] = err.Error()
				continue
			}
		}
		res.Images = append(res.Images, img.Image)
		res.Count++
		res.Size += img.Size
	}
	return res, nil
}
