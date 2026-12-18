package linkerd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var order = []string{"linkerd-identity", "linkerd-destination", "linkerd-proxy-injector", "linkerd-pki-guardian"}

var errTarget = errors.New("Linkerd deployment does not match the target chart")

func imagesMatch(want, live []core.Container) bool {
	for _, expected := range want {
		if !slices.ContainsFunc(live, func(c core.Container) bool {
			return c.Name == expected.Name && c.Image == expected.Image
		}) {
			return false
		}
	}
	return true
}

func ready(ctx context.Context, c client.Reader, desired resources, name string) error {
	var d apps.Deployment
	if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, &d); err != nil {
		return err
	}
	// A fully available old ReplicaSet is not proof that the target was applied.
	o := desired["Deployment/"+Namespace+"/"+name]
	var target apps.Deployment
	if o == nil || runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &target) != nil ||
		!imagesMatch(target.Spec.Template.Spec.Containers, d.Spec.Template.Spec.Containers) ||
		!imagesMatch(target.Spec.Template.Spec.InitContainers, d.Spec.Template.Spec.InitContainers) {
		return fmt.Errorf("%w: %s", errTarget, name)
	}
	if d.UID == "" || d.Spec.Paused || d.DeletionTimestamp != nil || d.Spec.Replicas == nil || d.Status.AvailableReplicas < *d.Spec.Replicas || d.Status.Replicas != d.Status.UpdatedReplicas || systemcomponents.AssertDeploymentReady(&d) != nil {
		return fmt.Errorf("waiting for %s rollout", name)
	}
	return nil
}

func endpoints(ctx context.Context, c client.Reader) error {
	var list discovery.EndpointSliceList
	if err := c.List(ctx, &list, client.InNamespace(Namespace)); err != nil {
		return err
	}
	serving := map[string]bool{}
	for _, slice := range list.Items {
		if slice.DeletionTimestamp != nil {
			continue
		}
		for _, e := range slice.Endpoints {
			if len(e.Addresses) > 0 && e.Conditions.Ready != nil && *e.Conditions.Ready && (e.Conditions.Terminating == nil || !*e.Conditions.Terminating) {
				serving[slice.Labels[discovery.LabelServiceName]] = true
			}
		}
	}
	for _, ref := range managed {
		if ref.GetKind() == "Service" && !serving[ref.GetName()] {
			return fmt.Errorf("no ready endpoint for %s", ref.GetName())
		}
	}
	return nil
}

func await(ctx context.Context, c client.Reader, desired resources) error {
	var reason error
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		for _, name := range order {
			if reason = ready(ctx, c, desired, name); reason != nil {
				return false, permanent(reason)
			}
		}
		reason = endpoints(ctx, c)
		return reason == nil, permanent(reason)
	})
	if err != nil {
		return fmt.Errorf("Linkerd not ready (%v): %w", reason, err)
	}
	return nil
}

func permanent(err error) error {
	if errors.Is(err, errTarget) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return err
	}
	return nil
}
