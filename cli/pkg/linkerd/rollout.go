package linkerd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	"helm.sh/helm/v3/pkg/kube"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
	if desired != nil {
		o := desired["Deployment/"+Namespace+"/"+name]
		var target apps.Deployment
		if o == nil || runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &target) != nil ||
			!imagesMatch(target.Spec.Template.Spec.Containers, d.Spec.Template.Spec.Containers) ||
			!imagesMatch(target.Spec.Template.Spec.InitContainers, d.Spec.Template.Spec.InitContainers) {
			return fmt.Errorf("%w: %s", errTarget, name)
		}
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

func await(ctx context.Context, c client.Reader, desired resources, names ...string) error {
	var reason error
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		for _, name := range names {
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

// Helm normally patches all Deployments at once. Use disjoint lists with
// matching originals so that Helm cannot prune the other rollout stages.
type rolling struct {
	kube.Interface
	ctx      context.Context
	client   client.Reader
	pins     *checkpoint
	baseline kube.ResourceList
	desired  resources
}

// An install over transferred objects must go through Helm's adoption path.
func (rolling) Create(kube.ResourceList) (*kube.Result, error) {
	return nil, fmt.Errorf("refusing to create resources during Linkerd transfer")
}

func (r rolling) Update(previous, target kube.ResourceList, force bool) (*kube.Result, error) {
	if force || len(previous) != len(managed) || len(target) != len(managed) || len(previous.Difference(target)) != 0 {
		return nil, fmt.Errorf("refusing to replace or prune Linkerd resources")
	}
	if r.baseline != nil {
		if len(r.baseline) != len(target) || len(r.baseline.Difference(target)) != 0 {
			return nil, fmt.Errorf("Linkerd migration baseline does not match target")
		}
		previous = r.baseline
	}
	// Overlay public data on the in-memory patch target, never the stored
	// release manifest. Updating Linkerd values must not clear live bundles
	// even briefly while the injector rolls out.
	bundles := map[string]string{}
	id, err := credentials(r.ctx, r.client, bundles, false)
	if err != nil {
		return nil, err
	}
	if id != r.pins.Trust {
		return nil, fmt.Errorf("Linkerd trust changed before rollout")
	}
	var shared kube.ResourceList
	workloads := map[string]kube.ResourceList{}
	for _, obj := range target {
		if obj.Mapping.GroupVersionKind.Kind == "ConfigMap" && obj.Name == "linkerd-config" {
			cm, ok := obj.Object.(*unstructured.Unstructured)
			if !ok {
				return nil, fmt.Errorf("invalid Linkerd ConfigMap target")
			}
			raw, _, _ := unstructured.NestedString(cm.Object, "data", "values")
			values, err := withBundles(raw, bundles)
			if err != nil {
				return nil, err
			}
			if err := unstructured.SetNestedField(cm.Object, values, "data", "values"); err != nil {
				return nil, err
			}
		}
		if obj.Mapping.GroupVersionKind.Kind == "Deployment" {
			workloads[obj.Name] = kube.ResourceList{obj}
		} else {
			shared = append(shared, obj)
		}
	}
	if len(workloads) != len(order) {
		return nil, fmt.Errorf("unexpected Linkerd deployment set")
	}
	result := &kube.Result{}
	apply := func(batch kube.ResourceList) error {
		if err := r.pins.verify(r.ctx, r.client, r.pins.Source > 0); err != nil {
			return err
		}
		updated, err := r.Interface.Update(previous.Intersect(batch), batch, false)
		if err != nil {
			return err
		}
		if len(updated.Created)+len(updated.Deleted) != 0 {
			return fmt.Errorf("unexpected change to Linkerd inventory")
		}
		result.Updated = append(result.Updated, updated.Updated...)
		return nil
	}
	if err := apply(shared); err != nil {
		return result, err
	}
	if err := verifyBundles(r.ctx, r.client, bundles); err != nil {
		return result, err
	}
	if err := checkServices(r.ctx, r.client, r.desired); err != nil {
		return result, err
	}
	for _, name := range order {
		if len(workloads[name]) != 1 {
			return result, fmt.Errorf("missing deployment %s", name)
		}
		if err := apply(workloads[name]); err != nil {
			return result, err
		}
		if err := await(r.ctx, r.client, r.desired, name); err != nil {
			return result, err
		}
	}
	// Helm may mark this revision deployed only after the whole rollout.
	if err := await(r.ctx, r.client, r.desired, order...); err != nil {
		return result, err
	}
	return result, r.pins.verify(r.ctx, r.client, r.pins.Source > 0)
}

// Ignore API-assigned addresses and defaulted fields, but never change
// where existing clients connect or which endpoints receive their traffic.
func checkServices(ctx context.Context, c client.Reader, desired resources) error {
	for key, o := range desired {
		if o.GetKind() != "Service" {
			continue
		}
		var want, live core.Service
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, &want); err != nil {
			return err
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(&want), &live); err != nil {
			return err
		}
		for _, svc := range []*core.Service{&want, &live} {
			for i, p := range svc.Spec.Ports {
				if p.Protocol == "" {
					svc.Spec.Ports[i].Protocol = core.ProtocolTCP
				}
			}
		}
		if live.Spec.ClusterIP == "" || (live.Spec.ClusterIP == core.ClusterIPNone) != (want.Spec.ClusterIP == core.ClusterIPNone) ||
			(live.Spec.Type != "" && live.Spec.Type != core.ServiceTypeClusterIP) ||
			!maps.Equal(want.Spec.Selector, live.Spec.Selector) || !slices.Equal(want.Spec.Ports, live.Spec.Ports) {
			return fmt.Errorf("unexpected Linkerd service configuration: %s", key)
		}
	}
	return nil
}
