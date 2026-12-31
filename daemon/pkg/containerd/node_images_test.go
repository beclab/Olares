package containerd

import (
	"context"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	criapi "k8s.io/cri-api/pkg/apis"
	cri "k8s.io/cri-api/pkg/apis/runtime/v1"
)

type testImages struct {
	criapi.ImageManagerService
	items   []*cri.Image
	removed []string
}

func (m *testImages) ListImages(context.Context, *cri.ImageFilter) ([]*cri.Image, error) {
	return m.items, nil
}
func (m *testImages) ImageStatus(_ context.Context, spec *cri.ImageSpec, _ bool) (*cri.ImageStatusResponse, error) {
	for _, img := range m.items {
		if img.Id == spec.Image {
			return &cri.ImageStatusResponse{Image: img}, nil
		}
	}
	return &cri.ImageStatusResponse{}, nil
}
func (m *testImages) RemoveImage(_ context.Context, spec *cri.ImageSpec) error {
	m.removed = append(m.removed, spec.Image)
	return nil
}

type testPods struct {
	criapi.RuntimeService
	containers []*cri.Container
	afterList  []*cri.Container
}

func (p *testPods) ListContainers(context.Context, *cri.ContainerFilter) ([]*cri.Container, error) {
	current := p.containers
	if p.afterList != nil {
		p.containers, p.afterList = p.afterList, nil
	}
	return current, nil
}

func TestNodeImageRunningPods(t *testing.T) {
	labels := func(ns, pod string) map[string]string {
		return map[string]string{"io.kubernetes.pod.namespace": ns, "io.kubernetes.pod.name": pod}
	}
	image := &cri.Image{Id: "id", RepoTags: []string{"app:v1"}, RepoDigests: []string{"app@sha256:abc"}}
	usage := imageUsage([]*cri.Container{
		{State: cri.ContainerState_CONTAINER_RUNNING, ImageId: "id", ImageRef: "app@sha256:abc", Labels: labels("z", "app")},
		{State: cri.ContainerState_CONTAINER_RUNNING, Image: &cri.ImageSpec{Image: "app:v1"}, Labels: labels("z", "app")},
		{State: cri.ContainerState_CONTAINER_RUNNING, ImageRef: "app@sha256:abc", Labels: labels("a", "app")},
		{State: cri.ContainerState_CONTAINER_EXITED, ImageId: "id", Labels: labels("a", "old")},
		{State: cri.ContainerState_CONTAINER_RUNNING, ImageId: "id", Id: "unlabelled", PodSandboxId: "sandbox"},
		{State: cri.ContainerState_CONTAINER_RUNNING, ImageId: "id", Labels: labels("", "partial")},
	})
	s := nodeImageServices{}
	got := s.nodeImage(image, usage)
	if !got.InUse || strings.Join(got.Pods, ",") != "a/app,z/app" {
		t.Fatalf("unexpected image usage: %+v", got)
	}
}

func TestNodeImageReferencesWithoutVisiblePods(t *testing.T) {
	for _, state := range []cri.ContainerState{
		cri.ContainerState_CONTAINER_CREATED, cri.ContainerState_CONTAINER_EXITED,
		cri.ContainerState_CONTAINER_UNKNOWN, cri.ContainerState_CONTAINER_RUNNING,
	} {
		t.Run(state.String(), func(t *testing.T) {
			c := &cri.Container{ImageId: "busy", State: state}
			if state != cri.ContainerState_CONTAINER_RUNNING {
				c.Labels = map[string]string{"io.kubernetes.pod.namespace": "ns", "io.kubernetes.pod.name": "old"}
			}
			m := &testImages{items: []*cri.Image{{Id: "busy"}, {Id: "free"}}}
			s := nodeImageServices{images: m, runtime: &testPods{containers: []*cri.Container{c}}}
			ctx := context.Background()
			views, err := s.inventory(ctx)
			if err != nil || !views[0].InUse || views[0].Pods == nil || len(views[0].Pods) != 0 || views[1].InUse {
				t.Fatal(views, err)
			}
			if e, ok := s.remove(ctx, "busy").(*fiber.Error); !ok || e.Code != 409 {
				t.Fatal("expected a conflict for direct deletion", e)
			}
			p, err := s.prune(ctx, &NodePruneRequest{Node: "a", Preview: true})
			if err != nil || p.Count != 1 || p.Images[0].Id != "free" || len(m.removed) != 0 {
				t.Fatal(p, err, m.removed)
			}
			// The legacy local endpoint has no revision but enforces the same protection.
			p, err = s.prune(ctx, nil)
			if err != nil || p.Revision != "" || strings.Join(m.removed, ",") != "free" {
				t.Fatal(p, err, m.removed)
			}
		})
	}
}

func TestNodeImagePruneAndProtection(t *testing.T) {
	m := &testImages{items: []*cri.Image{
		{Id: "used", Size: 400}, {Id: "unused", Size: 200},
		{Id: "pin", Pinned: true, Size: 100}, {Id: "sandbox", RepoTags: []string{"pause:3.10"}},
	}}
	pods := &testPods{containers: []*cri.Container{{
		Id: "c", ImageId: "used", State: cri.ContainerState_CONTAINER_RUNNING,
		Labels: map[string]string{"io.kubernetes.pod.namespace": "ns", "io.kubernetes.pod.name": "app"},
	}}}
	s := nodeImageServices{images: m, runtime: pods}
	ctx := context.Background()
	if err := s.remove(ctx, "used"); err == nil || !strings.Contains(err.Error(), "ns/app") {
		t.Fatal(err)
	}
	for _, id := range []string{"pin", "sandbox", "unknown"} {
		if s.remove(ctx, id) == nil {
			t.Fatal("deleted", id)
		}
	}
	p, err := s.prune(ctx, &NodePruneRequest{Node: "a", Preview: true})
	if err != nil || p.Count != 1 || p.Size != 200 || !strings.HasPrefix(p.Revision, "sha256:") || len(m.removed) != 0 {
		t.Fatal(p, err)
	}
	confirm := &NodePruneRequest{Node: "a", Revision: p.Revision}
	pods.containers = append(pods.containers, &cri.Container{Id: "new", ImageId: "unused"})
	_, err = s.prune(ctx, confirm)
	if e, ok := err.(*fiber.Error); !ok || e.Code != 409 || len(m.removed) != 0 {
		t.Fatal("expected a conflict for an image acquired after preview", err, m.removed)
	}
	empty, err := s.prune(ctx, &NodePruneRequest{Node: "a", Preview: true})
	if err != nil || empty.Count != 0 || empty.Revision == "" || empty.Revision == p.Revision {
		t.Fatal("expected a distinct revision for an empty preview", empty, err)
	}
	pods.containers = pods.containers[:1]
	p, err = s.prune(ctx, confirm)
	if err != nil || p.Count != 1 || p.Size != 200 || strings.Join(m.removed, ",") != "unused" {
		t.Fatal(p, err, m.removed)
	}
}

func TestPruneRevisionBindsNodeAndCandidatesBeforeAnyRemoval(t *testing.T) {
	ctx := context.Background()
	a, b, c := &cri.Image{Id: "a"}, &cri.Image{Id: "b"}, &cri.Image{Id: "c"}
	m := &testImages{items: []*cri.Image{b, a}}
	s := nodeImageServices{images: m, runtime: &testPods{}}
	p, err := s.prune(ctx, &NodePruneRequest{Node: "worker", Preview: true})
	if err != nil || p.Count != 2 {
		t.Fatal(p, err)
	}
	for _, tc := range []struct {
		name, node string
		images     []*cri.Image
	}{
		{"added", "worker", []*cri.Image{a, b, c}},
		{"removed", "worker", []*cri.Image{a}},
		{"replaced", "worker", []*cri.Image{a, c}},
		{"pinned", "worker", []*cri.Image{a, {Id: "b", Pinned: true}}},
		{"different node", "master", []*cri.Image{a, b}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.items = tc.images
			_, err := s.prune(ctx, &NodePruneRequest{Node: tc.node, Revision: p.Revision})
			if e, ok := err.(*fiber.Error); !ok || e.Code != 409 || len(m.removed) != 0 {
				t.Fatal("expected a conflict before removal", err, m.removed)
			}
		})
	}
	m.items = []*cri.Image{a, b, {Id: "other", Pinned: true}}
	result, err := s.prune(ctx, &NodePruneRequest{Node: "worker", Revision: p.Revision})
	if err != nil || result.Count != 2 || strings.Join(m.removed, ",") != "a,b" {
		t.Fatal("ordering and protected images must not affect revision", result, err, m.removed)
	}
}

func TestPruneRechecksReferencesAfterRevisionMatch(t *testing.T) {
	ctx := context.Background()
	m := &testImages{items: []*cri.Image{{Id: "a", Size: 1}, {Id: "b", Size: 2}, {Id: "c", Size: 3}}}
	pods := &testPods{containers: []*cri.Container{{ImageId: "c"}}}
	s := nodeImageServices{images: m, runtime: pods}
	p, err := s.prune(ctx, &NodePruneRequest{Node: "worker", Preview: true})
	if err != nil || p.Count != 2 {
		t.Fatal(p, err)
	}
	// After the execution snapshot, a becomes referenced and c becomes unused.
	pods.afterList = []*cri.Container{{ImageId: "a", State: cri.ContainerState_CONTAINER_EXITED}}
	result, err := s.prune(ctx, &NodePruneRequest{Node: "worker", Revision: p.Revision})
	if err != nil || result.Count != 1 || result.Size != 2 || result.Errors["a"] == "" || strings.Join(m.removed, ",") != "b" {
		t.Fatal(result, err, m.removed)
	}
}
