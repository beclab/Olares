package deviceaccess

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	NodeLabel     = "app.bytetrade.io/device-access-node"
	WorkloadLabel = "app.bytetrade.io/device-access-workload"
	PodUIDLabel   = "app.bytetrade.io/device-access-pod-uid"

	// GatewayContainerName is the BlueZ gateway sidecar injected into every
	// Pod with a Bluetooth attachment. Only such Pods can hold device access.
	GatewayContainerName = "bluez-dbus-proxy"
)

// HasGateway reports whether pod carries the BlueZ gateway sidecar.
func HasGateway(pod *corev1.Pod) bool {
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == GatewayContainerName {
			return true
		}
	}
	return false
}

// SafeLabelValue preserves ordinary Kubernetes label values and hashes values
// that exceed label syntax or length constraints. Writers and readers must use
// this function before storing or selecting grant labels.
func SafeLabelValue(value string) string {
	if len(validation.IsValidLabelValue(value)) == 0 {
		return value
	}
	digest := sha256.Sum256([]byte(value))
	return "sha256-" + hex.EncodeToString(digest[:16])
}

// FindBluetoothAudioGrant locates the Application and Bluetooth attachments
// that authorize a workload on a node.
func FindBluetoothAudioGrant(applications []appv1alpha1.Application, namespace, node, workload string) (*appv1alpha1.Application, []appv1alpha1.Attachment) {
	for i := range applications {
		application := &applications[i]
		if application.Spec.Namespace != namespace {
			continue
		}
		var attachments []appv1alpha1.Attachment
		for _, attachment := range application.Spec.Attachments {
			if attachment.Type != "device.bluetooth" || attachment.Workload != workload || attachment.Node != node {
				continue
			}
			if hasAudioPermission(attachment.Permissions) {
				attachments = append(attachments, attachment)
			}
		}
		if len(attachments) > 0 {
			return application, attachments
		}
	}
	return nil, nil
}

// BuildGrantSpec derives the node-local authorization spec from the same
// Application, session and inventory facts used by the legacy HTTP endpoint.
// Only online/selectable adapters and capabilities are included.
func BuildGrantSpec(pod *corev1.Pod, workload string, application *appv1alpha1.Application, attachments []appv1alpha1.Attachment, sessions []appv1alpha1.BluetoothSession, inventory deviceinventory.Inventory) appv1alpha1.DeviceAccessGrantSpec {
	spec := appv1alpha1.DeviceAccessGrantSpec{
		Owner: application.Spec.Owner, AppName: application.Spec.Name,
		Workload: workload, PodName: pod.Name, PodUID: pod.UID, Node: pod.Spec.NodeName,
		Adapters:     []appv1alpha1.DeviceAccessAdapterGrant{},
		Capabilities: []appv1alpha1.DeviceAccessCapability{},
	}

	adapterByRef := make(map[string]deviceinventory.Item, len(inventory.Bluetooth))
	for _, adapter := range inventory.Bluetooth {
		if adapter.Online && adapter.Selectable {
			adapterByRef[adapter.ResourceName] = adapter
		}
	}
	permissionsByAdapter := make(map[string]map[string]struct{}, len(attachments))
	for _, attachment := range attachments {
		adapter, available := adapterByRef[attachment.Ref]
		if !available {
			continue
		}
		permissions := audioPermissionSet(attachment.Permissions)
		if len(permissions) == 0 {
			continue
		}
		if existing := permissionsByAdapter[attachment.Ref]; existing != nil {
			for permission := range permissions {
				existing[permission] = struct{}{}
			}
			continue
		}
		permissionsByAdapter[attachment.Ref] = permissions
		spec.Adapters = append(spec.Adapters, appv1alpha1.DeviceAccessAdapterGrant{
			Ref: attachment.Ref, Adapter: adapter.Adapter,
			Permissions: permissionValues(permissions),
		})
	}
	// Duplicate attachments for one adapter are merged above; rebuild the
	// adapter permissions after all attachments have been processed.
	for i := range spec.Adapters {
		spec.Adapters[i].Permissions = permissionValues(permissionsByAdapter[spec.Adapters[i].Ref])
	}

	audioByRef := make(map[string]deviceinventory.Item, len(inventory.Audio))
	for _, item := range inventory.Audio {
		if item.Transport == "bluetooth" {
			audioByRef[item.ResourceName] = item
		}
	}
	seen := make(map[string]struct{})
	for _, session := range sessions {
		if session.Spec.Owner != application.Spec.Owner || session.Spec.AppName != application.Spec.Name ||
			session.Spec.Workload != workload || session.Status.Holder == nil ||
			session.Status.Holder.PodUID != pod.UID || session.Status.HolderEpoch < 1 {
			continue
		}
		permissions, granted := permissionsByAdapter[session.Spec.AdapterRef]
		if !granted {
			continue
		}
		for _, capability := range session.Status.Capabilities {
			if capability.Type != "device.audio" || capability.State != appv1alpha1.BluetoothCapabilityStateReady {
				continue
			}
			if _, allowed := permissions["audio."+capability.Direction]; !allowed {
				continue
			}
			item, exists := audioByRef[capability.Ref]
			if !exists || item.AdapterRef != session.Spec.AdapterRef ||
				normalizeAddress(item.Address) != normalizeAddress(session.Spec.Address) ||
				!item.Online || !item.Selectable {
				continue
			}
			key := capability.Ref + "\x00" + capability.Direction
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			spec.Capabilities = append(spec.Capabilities, appv1alpha1.DeviceAccessCapability{
				SessionRef: session.Name, HolderEpoch: session.Status.HolderEpoch,
				Type: appv1alpha1.DeviceAccessCapabilityTypeAudio,
				Ref:  capability.Ref, AdapterRef: session.Spec.AdapterRef, Adapter: session.Spec.Adapter,
				Address: normalizeAddress(session.Spec.Address), Direction: appv1alpha1.DeviceAccessDirection(capability.Direction),
				Backend: item.Backend, SessionManager: item.SessionManager,
				Profiles: append([]string(nil), item.Profiles...), State: appv1alpha1.DeviceAccessCapabilityStateReady,
			})
		}
	}

	sort.Slice(spec.Adapters, func(i, j int) bool { return spec.Adapters[i].Ref < spec.Adapters[j].Ref })
	sort.Slice(spec.Capabilities, func(i, j int) bool {
		if spec.Capabilities[i].Ref != spec.Capabilities[j].Ref {
			return spec.Capabilities[i].Ref < spec.Capabilities[j].Ref
		}
		return spec.Capabilities[i].Direction < spec.Capabilities[j].Direction
	})
	return spec
}

func hasAudioPermission(permissions []string) bool {
	for _, permission := range permissions {
		if permission == appv1alpha1.AttachmentPermissionAudioCapture || permission == appv1alpha1.AttachmentPermissionAudioPlayback {
			return true
		}
	}
	return false
}

func audioPermissionSet(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == appv1alpha1.AttachmentPermissionAudioCapture || value == appv1alpha1.AttachmentPermissionAudioPlayback {
			result[value] = struct{}{}
		}
	}
	return result
}

func permissionValues(values map[string]struct{}) []appv1alpha1.DeviceAccessPermission {
	result := make([]appv1alpha1.DeviceAccessPermission, 0, len(values))
	for value := range values {
		result = append(result, appv1alpha1.DeviceAccessPermission(value))
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}

func normalizeAddress(address string) string {
	return strings.ToUpper(strings.TrimSpace(address))
}
