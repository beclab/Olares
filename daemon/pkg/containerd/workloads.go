package containerd

import (
	"context"
	"fmt"
	"time"

	"github.com/beclab/Olares/cli/pkg/imageref"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"
)

// Read the same pod templates as doctor images, including scaled-to-zero
// workloads and suspended schedules. A partial scan cannot establish disuse.
func workloadImageRefs(ctx context.Context, client kubernetes.Interface) (sets.Set[string], error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	refs := sets.New[string]()
	add := func(spec *corev1.PodSpec) {
		for _, containers := range [][]corev1.Container{spec.InitContainers, spec.Containers} {
			for _, c := range containers {
				refs.Insert(imageref.MatchKeys(c.Image)...)
			}
		}
	}

	apps, batch := client.AppsV1(), client.BatchV1()
	opts := metav1.ListOptions{}
	deployments, err := apps.Deployments(metav1.NamespaceAll).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	for i := range deployments.Items {
		add(&deployments.Items[i].Spec.Template.Spec)
	}
	statefulSets, err := apps.StatefulSets(metav1.NamespaceAll).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("list statefulsets: %w", err)
	}
	for i := range statefulSets.Items {
		add(&statefulSets.Items[i].Spec.Template.Spec)
	}
	daemonSets, err := apps.DaemonSets(metav1.NamespaceAll).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("list daemonsets: %w", err)
	}
	for i := range daemonSets.Items {
		add(&daemonSets.Items[i].Spec.Template.Spec)
	}
	jobs, err := batch.Jobs(metav1.NamespaceAll).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	for i := range jobs.Items {
		add(&jobs.Items[i].Spec.Template.Spec)
	}
	cronJobs, err := batch.CronJobs(metav1.NamespaceAll).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("list cronjobs: %w", err)
	}
	for i := range cronJobs.Items {
		add(&cronJobs.Items[i].Spec.JobTemplate.Spec.Template.Spec)
	}
	return refs, nil
}
