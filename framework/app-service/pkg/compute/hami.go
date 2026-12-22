package compute

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func createHAMIBinding(ctx context.Context, c client.Client, allocation Allocation) error {
	if !IsHAMIMode(allocation.Mode) {
		return nil
	}
	name := hamiBindingName(allocation)
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(hamiGPUBindingAPIVersion)
	obj.SetKind(hamiGPUBindingKind)
	obj.SetName(name)
	obj.SetLabels(map[string]string{
		managedByLabelKey:               managedByAppService,
		constants.ApplicationNameLabel:  allocation.AppName,
		constants.ApplicationOwnerLabel: allocation.Owner,
		allocationModeLabelKey:          allocation.Mode,
	})
	if allocation.Consumer != "" {
		labels := obj.GetLabels()
		labels[constants.AppGPUConsumerLabel] = allocation.Consumer
		obj.SetLabels(labels)
	}
	spec := map[string]any{
		"uuid":    allocation.DeviceID,
		"appName": allocation.AppName,
		"owner":   allocation.Owner,
		"podSelector": map[string]any{
			"matchLabels": map[string]any{
				constants.ApplicationNameLabel:  allocation.AppName,
				constants.ApplicationOwnerLabel: allocation.Owner,
			},
		},
	}
	// Omit spec.memory when the allocation does not partition memory
	// (Exclusive / TimeSlice — buildAllocation persists Memory=0 for
	// these). Leaving Spec.Memory nil keeps HAMI from emitting the
	// per-pod gpumem annotation, so the pod is not artificially capped
	// below the device's full capacity.
	if allocation.Consumer != "" {
		spec["consumer"] = allocation.Consumer
	}
	if allocation.Memory > 0 {
		mem := resource.NewQuantity(allocation.Memory/mib, resource.DecimalSI)
		spec["memory"] = mem.String()
	}
	obj.Object["spec"] = spec

	if err := c.Create(ctx, obj); err != nil {
		if apierrors.IsAlreadyExists(err) {
			current := &unstructured.Unstructured{}
			current.SetAPIVersion(hamiGPUBindingAPIVersion)
			current.SetKind(hamiGPUBindingKind)
			if getErr := c.Get(ctx, client.ObjectKey{Name: name}, current); getErr != nil {
				return getErr
			}
			labels := current.GetLabels()
			if labels[managedByLabelKey] != managedByAppService || labels[constants.ApplicationNameLabel] != allocation.AppName || labels[constants.ApplicationOwnerLabel] != allocation.Owner {
				return fmt.Errorf("GPU binding %s has a different owner", name)
			}
			current.SetLabels(obj.GetLabels())
			current.Object["spec"] = obj.Object["spec"]
			return c.Update(ctx, current)
		}
		return err
	}
	return nil
}

func hamiBindingName(allocation Allocation) string {
	raw := fmt.Sprintf("%s-%s-%s", allocation.AppName, allocation.Owner, allocation.DeviceID)
	hashed := raw
	// Rows without a consumer keep their original name so bindings written
	// before consumers existed are never recreated.
	if allocation.Consumer != "" {
		hashed = fmt.Sprintf("%s-%s-%s-%s", allocation.AppName, allocation.Owner, allocation.Consumer, allocation.DeviceID)
	}
	sum := sha256.Sum256([]byte(hashed))
	suffix := "-" + hex.EncodeToString(sum[:])[:8]

	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if maxOut := 63 - len(suffix); len(out) > maxOut {
		out = strings.Trim(out[:maxOut], "-.")
	}
	if out == "" {
		return "gpu-binding"
	}
	return out + suffix
}

func deleteHAMIBindingsForApp(ctx context.Context, c client.Client, appName, owner string) error {
	list := &unstructured.UnstructuredList{}
	list.SetAPIVersion(hamiGPUBindingAPIVersion)
	list.SetKind(hamiGPUBindingListKind)
	selector := client.MatchingLabels{
		managedByLabelKey:               managedByAppService,
		constants.ApplicationNameLabel:  appName,
		constants.ApplicationOwnerLabel: owner,
	}
	if err := c.List(ctx, list, selector); err != nil {
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	for i := range list.Items {
		item := &list.Items[i]
		uid, rv := item.GetUID(), item.GetResourceVersion()
		if err := c.Delete(ctx, item, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete GPU binding %s: %w", item.GetName(), err)
		}
	}
	return nil
}

const hamiGPUBindingCRDName = "gpubindings.gpu.bytetrade.io"

var consumerAwareHAMI atomic.Bool

// ErrHAMIConsumerUnsupported means the installed GPUBinding CRD predates
// spec.consumer: the API server would prune the field and HAMI would match
// every binding of the app to every consumer.
var ErrHAMIConsumerUnsupported = errors.New("the GPU scheduler is too old for apps declaring workload accelerators; finish upgrading Olares first")

// RequireConsumerAwareHAMI checks that the GPUBinding CRD carries
// spec.consumer. A positive answer is cached: the CRD is never downgraded
// under a running app-service.
func RequireConsumerAwareHAMI(ctx context.Context, c client.Client) error {
	if consumerAwareHAMI.Load() {
		return nil
	}
	crd := &unstructured.Unstructured{}
	crd.SetAPIVersion("apiextensions.k8s.io/v1")
	crd.SetKind("CustomResourceDefinition")
	if err := c.Get(ctx, client.ObjectKey{Name: hamiGPUBindingCRDName}, crd); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return ErrHAMIConsumerUnsupported
		}
		return fmt.Errorf("read %s: %w", hamiGPUBindingCRDName, err)
	}
	versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
	for _, version := range versions {
		v, ok := version.(map[string]any)
		if !ok {
			continue
		}
		if _, found, _ := unstructured.NestedMap(v, "schema", "openAPIV3Schema", "properties", "spec", "properties", "consumer"); found {
			consumerAwareHAMI.Store(true)
			return nil
		}
	}
	return ErrHAMIConsumerUnsupported
}
