package containerd

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	cri "k8s.io/cri-api/pkg/apis/runtime/v1"
	"k8s.io/utils/ptr"
)

func TestPruneProtectsWorkloadTemplatesWithoutContainers(t *testing.T) {
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("a", 64)
	template := func(image string) corev1.PodTemplateSpec {
		return corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Image: image}}}}
	}
	stopped := template("nginx")
	stopped.Spec.InitContainers = []corev1.Container{{Image: "docker.io/postgres:17-alpine"}}
	meta := metav1.ObjectMeta{Name: "app", Namespace: "other"}
	kube := fake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: meta, Spec: appsv1.DeploymentSpec{Replicas: ptr.To(int32(0)), Template: stopped}},
		&appsv1.StatefulSet{ObjectMeta: meta, Spec: appsv1.StatefulSetSpec{Replicas: ptr.To(int32(0)), Template: template("team/data:1")}},
		&appsv1.DaemonSet{ObjectMeta: meta, Spec: appsv1.DaemonSetSpec{Template: template("mirror.local/team/agent@" + digest)}},
		&batchv1.Job{ObjectMeta: meta, Spec: batchv1.JobSpec{Template: template("team/job:2")}},
		&batchv1.CronJob{ObjectMeta: meta, Spec: batchv1.CronJobSpec{Suspend: ptr.To(true), JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{Template: template("team/cron:3")}}}},
	)
	images := &testImages{items: []*cri.Image{
		{Id: "web", RepoTags: []string{"docker.io/library/nginx:latest"}},
		{Id: "init", RepoTags: []string{"docker.io/library/postgres:17-alpine"}},
		{Id: "db", RepoTags: []string{"other:v1", "docker.io/team/data:1"}},
		{Id: "agent", RepoDigests: []string{"docker.io/team/agent@" + digest}},
		{Id: "job", RepoTags: []string{"docker.io/team/job:2"}},
		{Id: "cron", RepoTags: []string{"docker.io/team/cron:3"}},
		{Id: "old", RepoTags: []string{"docker.io/team/job:1"}, Size: 42},
	}}
	s := nodeImageServices{images: images, runtime: &testPods{}}
	before, err := s.prune(ctx, &NodePruneRequest{Node: "worker", Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	// These template references were acquired after the original preview.
	s.workloads, err = workloadImageRefs(ctx, kube)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.prune(ctx, &NodePruneRequest{Node: "worker", Revision: before.Revision}); err == nil || len(images.removed) != 0 {
		t.Fatalf("accepted stale preview: %v, removed %v", err, images.removed)
	}
	views, err := s.inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.Id == "old" {
			continue
		}
		if !v.InUse || len(v.Pods) != 0 {
			t.Fatalf("expected workload-only reference: %+v", v)
		}
		if e, ok := s.remove(ctx, v.Id).(*fiber.Error); !ok || e.Code != 409 {
			t.Fatalf("expected conflict deleting %s: %v", v.Id, e)
		}
	}
	preview, err := s.prune(ctx, &NodePruneRequest{Node: "worker", Preview: true})
	if err != nil || preview.Count != 1 || preview.Images[0].Id != "old" || preview.Size != 42 || len(images.removed) != 0 {
		t.Fatal(preview, err, images.removed)
	}
	result, err := s.prune(ctx, nil)
	if err != nil || result.Count != 1 || strings.Join(images.removed, ",") != "old" {
		t.Fatal(result, err, images.removed)
	}
}

func TestWorkloadImageRefsFailsOnIncompleteScan(t *testing.T) {
	kube := fake.NewSimpleClientset()
	denied := errors.New("access denied")
	kube.PrependReactor("list", "cronjobs", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, denied
	})
	refs, err := workloadImageRefs(context.Background(), kube)
	if !errors.Is(err, denied) || refs != nil {
		t.Fatalf("incomplete scan returned refs %v, err %v", refs, err)
	}
}
