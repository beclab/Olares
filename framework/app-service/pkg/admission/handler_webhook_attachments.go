package admission

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/pkg/attachments"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	admissionv1 "k8s.io/api/admission/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const (
	attachmentInjectedAnnotation         = "app.bytetrade.io/attachments-injected"
	attachmentGroupsAnnotation           = "app.bytetrade.io/attachment-supplemental-groups"
	attachmentHostnameSelectorAnnotation = "app.bytetrade.io/attachment-hostname-selector-state"
	attachmentVolumePrefix               = "olares-attachment-"
	deviceResourcePrefix                 = "devices.bytetrade.io/"
	bluezVolumeName                      = "olares-bluez"
	bluezProxyContainerName              = "bluez-dbus-proxy"
	audioProxyContainerName              = "bluetooth-audio-proxy"
	audioProxyPrepareContainerName       = "bluetooth-audio-proxy-prepare"
	audioVolumeName                      = attachmentVolumePrefix + "audio"
	audioBrokerVolumeName                = attachmentVolumePrefix + "audio-broker"
	audioProxyTmpVolumeName              = attachmentVolumePrefix + "audio-proxy-tmp"
	gamepadProxyResourceName             = "devices.bytetrade.io/gamepad-proxy"
)

const deviceInventoryAnnotation = deviceinventory.Annotation

type nodeDeviceInventory = deviceinventory.Inventory

type attachmentHostnameSelectorState struct {
	OriginalPresent bool   `json:"originalPresent"`
	OriginalValue   string `json:"originalValue,omitempty"`
	AppliedValue    string `json:"appliedValue"`
}

// Olares hosts use the standard dialout, audio, and video group IDs for
// serial, audio, and video device nodes. Kubernetes supplementalGroups accepts
// numeric IDs only, so keep the device capability-to-GID policy here.
var deviceSupplementalGroups = map[string]int64{
	"device.serial": 20, // dialout
	"device.audio":  29, // audio
	"device.video":  44, // video
}

func (h *Handler) createAttachmentPatch(ctx context.Context, req *admissionv1.AdmissionRequest, tpl *corev1.PodTemplateSpec, cfg *appcfg.ApplicationConfig) ([]byte, error) {
	if tpl == nil || cfg == nil {
		return nil, nil
	}
	if _, declared := cfg.WorkloadOptions[req.Name]; !declared {
		return nil, nil
	}
	var applications appv1alpha1.ApplicationList
	if err := h.ctrlClient.List(ctx, &applications); err != nil {
		return nil, err
	}
	var application *appv1alpha1.Application
	for i := range applications.Items {
		if applications.Items[i].Spec.Namespace == req.Namespace {
			application = &applications.Items[i]
			break
		}
	}
	if application == nil {
		return nil, nil
	}
	before := append([]byte(nil), req.Object.Raw...)
	managedBefore := tpl.Annotations != nil && tpl.Annotations[attachmentInjectedAnnotation] == "true"
	cleanupManagedAttachments(tpl, managedBefore)
	if err := h.injectAttachments(ctx, tpl, req.Name, cfg, application); err != nil {
		return nil, err
	}
	var current []byte
	var err error
	switch req.Kind.Kind {
	case deployment:
		var workload appsv1.Deployment
		if err := json.Unmarshal(req.Object.Raw, &workload); err != nil {
			return nil, err
		}
		workload.Spec.Template = *tpl
		current, err = json.Marshal(&workload)
	case statefulSet:
		var workload appsv1.StatefulSet
		if err := json.Unmarshal(req.Object.Raw, &workload); err != nil {
			return nil, err
		}
		workload.Spec.Template = *tpl
		current, err = json.Marshal(&workload)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	patch := admission.PatchResponseFromRaw(before, current)
	return json.Marshal(patch.Patches)
}

func cleanupManagedAttachments(tpl *corev1.PodTemplateSpec, managedBefore bool) {
	restoreManagedHostnameSelector(tpl)
	if !managedBefore {
		return
	}
	volumes := tpl.Spec.Volumes[:0]
	for _, volume := range tpl.Spec.Volumes {
		if strings.HasPrefix(volume.Name, attachmentVolumePrefix) || volume.Name == bluezVolumeName {
			continue
		}
		volumes = append(volumes, volume)
	}
	tpl.Spec.Volumes = volumes
	initContainers := tpl.Spec.InitContainers[:0]
	for _, container := range tpl.Spec.InitContainers {
		if container.Name != audioProxyPrepareContainerName {
			initContainers = append(initContainers, container)
		}
	}
	tpl.Spec.InitContainers = initContainers
	containers := tpl.Spec.Containers[:0]
	for _, container := range tpl.Spec.Containers {
		if container.Name == bluezProxyContainerName || container.Name == audioProxyContainerName {
			continue
		}
		mounts := container.VolumeMounts[:0]
		for _, mount := range container.VolumeMounts {
			if strings.HasPrefix(mount.Name, attachmentVolumePrefix) || mount.Name == bluezVolumeName {
				continue
			}
			mounts = append(mounts, mount)
		}
		container.VolumeMounts = mounts
		envs := container.Env[:0]
		for _, env := range container.Env {
			if env.Name != "DBUS_SYSTEM_BUS_ADDRESS" && env.Name != "PULSE_SERVER" {
				envs = append(envs, env)
			}
		}
		container.Env = envs
		if managedBefore {
			for name := range container.Resources.Requests {
				if strings.HasPrefix(string(name), deviceResourcePrefix) {
					delete(container.Resources.Requests, name)
				}
			}
			for name := range container.Resources.Limits {
				if strings.HasPrefix(string(name), deviceResourcePrefix) {
					delete(container.Resources.Limits, name)
				}
			}
		}
		containers = append(containers, container)
	}
	tpl.Spec.Containers = containers
	if managedBefore {
		if tpl.Spec.SecurityContext != nil {
			managedGroups := previouslyInjectedDeviceGroups(tpl.Annotations)
			groups := tpl.Spec.SecurityContext.SupplementalGroups[:0]
			for _, group := range tpl.Spec.SecurityContext.SupplementalGroups {
				if _, managed := managedGroups[group]; !managed {
					groups = append(groups, group)
				}
			}
			tpl.Spec.SecurityContext.SupplementalGroups = groups
		}
	}
	if tpl.Annotations != nil {
		delete(tpl.Annotations, attachmentInjectedAnnotation)
		delete(tpl.Annotations, attachmentGroupsAnnotation)
	}
}

func restoreManagedHostnameSelector(tpl *corev1.PodTemplateSpec) {
	if tpl.Annotations == nil {
		return
	}
	raw, managed := tpl.Annotations[attachmentHostnameSelectorAnnotation]
	if !managed {
		return
	}
	delete(tpl.Annotations, attachmentHostnameSelectorAnnotation)

	var state attachmentHostnameSelectorState
	if err := json.Unmarshal([]byte(raw), &state); err != nil || state.AppliedValue == "" {
		// An unreadable ownership marker cannot prove that the current selector
		// belongs to attachment injection. Preserve it rather than widening the
		// workload's scheduling scope.
		return
	}
	current, present := tpl.Spec.NodeSelector[corev1.LabelHostname]
	if !present || current != state.AppliedValue {
		// A different current value may have been written by the manifest or
		// another controller after injection. It is no longer ours to restore.
		return
	}
	if state.OriginalPresent {
		tpl.Spec.NodeSelector[corev1.LabelHostname] = state.OriginalValue
		return
	}
	delete(tpl.Spec.NodeSelector, corev1.LabelHostname)
	if len(tpl.Spec.NodeSelector) == 0 {
		tpl.Spec.NodeSelector = nil
	}
}

func applyManagedHostnameSelector(tpl *corev1.PodTemplateSpec, workload, nodeName string) error {
	existing, originalPresent := tpl.Spec.NodeSelector[corev1.LabelHostname]
	if existing != "" && existing != nodeName {
		return fmt.Errorf("workload %s is already pinned to node %s, attachment requires %s", workload, existing, nodeName)
	}
	if !requiredAffinityAllowsHostname(tpl.Spec.Affinity, nodeName) {
		return fmt.Errorf("workload %s required node affinity excludes attachment node %s", workload, nodeName)
	}
	state := attachmentHostnameSelectorState{
		OriginalPresent: originalPresent,
		OriginalValue:   existing,
		AppliedValue:    nodeName,
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("record workload %s hostname selector ownership: %w", workload, err)
	}
	if tpl.Annotations == nil {
		tpl.Annotations = map[string]string{}
	}
	tpl.Annotations[attachmentHostnameSelectorAnnotation] = string(raw)
	if tpl.Spec.NodeSelector == nil {
		tpl.Spec.NodeSelector = map[string]string{}
	}
	tpl.Spec.NodeSelector[corev1.LabelHostname] = nodeName
	return nil
}

func (h *Handler) injectAttachments(ctx context.Context, tpl *corev1.PodTemplateSpec, workload string, cfg *appcfg.ApplicationConfig, application *appv1alpha1.Application) error {
	option, declared := cfg.WorkloadOptions[workload]
	if !declared {
		return nil
	}
	capabilities := make(map[string][]string)
	for _, capability := range option.Allow {
		capabilities[capability.Type] = capability.Containers
	}
	var nodeName string
	deviceAttached := false
	deviceGroups := make(map[int64]struct{})
	var bluetoothAttachments []appv1alpha1.Attachment
	injected := false
	for _, attachment := range application.Spec.Attachments {
		if attachment.Workload != workload {
			continue
		}
		targets, allowed := capabilities[attachment.Type]
		if !allowed {
			continue
		}
		injected = true
		if attachment.Node != "" {
			if nodeName != "" && nodeName != attachment.Node {
				return fmt.Errorf("workload %s attachments require different nodes", workload)
			}
			nodeName = attachment.Node
		}
		if attachment.Type == "folder" {
			hostPath, err := h.resolveAttachmentPath(ctx, cfg, attachment)
			if err != nil {
				return err
			}
			volumeName := attachmentVolumePrefix + attachment.Name
			hostPathType := corev1.HostPathDirectory
			tpl.Spec.Volumes = append(tpl.Spec.Volumes, corev1.Volume{Name: volumeName, VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: hostPath, Type: &hostPathType}}})
			if err := addMountToContainers(tpl, targets, corev1.VolumeMount{Name: volumeName, MountPath: "/olares/attachments/" + attachment.Name}); err != nil {
				return err
			}
			continue
		}
		if attachment.Type == "device.bluetooth" {
			if len(targets) != 1 {
				return fmt.Errorf("device capability %s must target exactly one container", attachment.Type)
			}
			if findContainer(tpl, targets[0]) == nil {
				return fmt.Errorf("target container %s not found", targets[0])
			}
			bluetoothAttachments = append(bluetoothAttachments, attachment)
			continue
		}
		if strings.HasPrefix(attachment.Type, "device.") {
			if len(targets) != 1 {
				return fmt.Errorf("device capability %s must target exactly one container", attachment.Type)
			}
			container := findContainer(tpl, targets[0])
			if container == nil {
				return fmt.Errorf("target container %s not found", targets[0])
			}
			if container.Resources.Requests == nil {
				container.Resources.Requests = corev1.ResourceList{}
			}
			if container.Resources.Limits == nil {
				container.Resources.Limits = corev1.ResourceList{}
			}
			quantity := resource.MustParse("1")
			container.Resources.Requests[corev1.ResourceName(attachment.Ref)] = quantity
			container.Resources.Limits[corev1.ResourceName(attachment.Ref)] = quantity
			if group, ok := deviceSupplementalGroups[attachment.Type]; ok {
				deviceGroups[group] = struct{}{}
			}
			deviceAttached = true
		}
	}
	if nodeName != "" {
		if err := applyManagedHostnameSelector(tpl, workload, nodeName); err != nil {
			return err
		}
	}
	if len(bluetoothAttachments) > 0 {
		resources, adapters := h.bluetoothSelectionMetadata(ctx, bluetoothAttachments)
		permissions := bluetoothAttachmentPermissions(bluetoothAttachments)
		if err := injectBluetooth(tpl, capabilities["device.bluetooth"], resources, adapters, permissions); err != nil {
			return err
		}
		if containsString(permissions, appv1alpha1.AttachmentPermissionAudioCapture) || containsString(permissions, appv1alpha1.AttachmentPermissionAudioPlayback) {
			audioTargets := capabilities["device.audio"]
			if len(audioTargets) == 0 {
				audioTargets = capabilities["device.bluetooth"]
			}
			if err := injectBluetoothAudio(tpl, audioTargets); err != nil {
				return err
			}
		}
		if containsString(permissions, appv1alpha1.AttachmentPermissionGamepadInput) {
			gamepadTargets := capabilities["device.gamepad"]
			if len(gamepadTargets) == 0 {
				gamepadTargets = capabilities["device.bluetooth"]
			}
			if err := injectBluetoothGamepadProxy(tpl, gamepadTargets); err != nil {
				return err
			}
		}
	}
	if deviceAttached {
		if tpl.Spec.SecurityContext == nil {
			tpl.Spec.SecurityContext = &corev1.PodSecurityContext{}
		}
		groups := make([]int64, 0, len(deviceGroups))
		for group := range deviceGroups {
			groups = append(groups, group)
		}
		sort.Slice(groups, func(i, j int) bool { return groups[i] < groups[j] })
		addedGroups := make([]string, 0, len(groups))
		for _, group := range groups {
			if !containsInt64(tpl.Spec.SecurityContext.SupplementalGroups, group) {
				tpl.Spec.SecurityContext.SupplementalGroups = append(tpl.Spec.SecurityContext.SupplementalGroups, group)
				addedGroups = append(addedGroups, strconv.FormatInt(group, 10))
			}
		}
		if len(addedGroups) > 0 {
			if tpl.Annotations == nil {
				tpl.Annotations = map[string]string{}
			}
			tpl.Annotations[attachmentGroupsAnnotation] = strings.Join(addedGroups, ",")
		}
	}
	if injected {
		if tpl.Annotations == nil {
			tpl.Annotations = map[string]string{}
		}
		tpl.Annotations[attachmentInjectedAnnotation] = "true"
	}
	return nil
}

func injectBluetoothGamepadProxy(tpl *corev1.PodTemplateSpec, targets []string) error {
	if len(targets) == 0 {
		return fmt.Errorf("Bluetooth gamepad permission requires device.bluetooth target containers")
	}
	quantity := resource.MustParse("1")
	for _, target := range targets {
		container := findContainer(tpl, target)
		if container == nil {
			return fmt.Errorf("target container %s not found", target)
		}
		if container.Resources.Requests == nil {
			container.Resources.Requests = corev1.ResourceList{}
		}
		if container.Resources.Limits == nil {
			container.Resources.Limits = corev1.ResourceList{}
		}
		container.Resources.Requests[corev1.ResourceName(gamepadProxyResourceName)] = quantity
		container.Resources.Limits[corev1.ResourceName(gamepadProxyResourceName)] = quantity
	}
	return nil
}

func (h *Handler) bluetoothSelectionMetadata(ctx context.Context, attachments []appv1alpha1.Attachment) (resources, adapters []string) {
	adapterByResource := make(map[string]string)
	for _, attachment := range attachments {
		adapterByResource[attachment.Ref] = ""
	}
	if h.ctrlClient == nil {
		for resource := range adapterByResource {
			resources = append(resources, resource)
		}
		sort.Strings(resources)
		return resources, nil
	}
	nodeInventories := make(map[string]nodeDeviceInventory)
	loadedNodes := make(map[string]struct{})
	for _, attachment := range attachments {
		if _, loaded := loadedNodes[attachment.Node]; loaded {
			continue
		}
		loadedNodes[attachment.Node] = struct{}{}
		var node corev1.Node
		if err := h.ctrlClient.Get(ctx, types.NamespacedName{Name: attachment.Node}, &node); err != nil {
			continue
		}
		var inventory nodeDeviceInventory
		if err := json.Unmarshal([]byte(node.Annotations[deviceInventoryAnnotation]), &inventory); err != nil {
			continue
		}
		nodeInventories[attachment.Node] = inventory
	}
	for _, attachment := range attachments {
		inventory, ok := nodeInventories[attachment.Node]
		if !ok {
			continue
		}
		for _, item := range inventory.Bluetooth {
			if item.ResourceName == attachment.Ref {
				adapterByResource[attachment.Ref] = item.Adapter
				break
			}
		}
	}
	resources = make([]string, 0, len(adapterByResource))
	for resource := range adapterByResource {
		resources = append(resources, resource)
	}
	sort.Strings(resources)
	for _, resource := range resources {
		if adapter := adapterByResource[resource]; adapter != "" {
			adapters = append(adapters, adapter)
		}
	}
	return resources, adapters
}

func previouslyInjectedDeviceGroups(annotations map[string]string) map[int64]struct{} {
	groups := make(map[int64]struct{})
	raw := annotations[attachmentGroupsAnnotation]
	for _, value := range strings.Split(raw, ",") {
		group, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			groups[group] = struct{}{}
		}
	}
	return groups
}

func containsInt64(values []int64, want int64) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func requiredAffinityAllowsHostname(affinity *corev1.Affinity, nodeName string) bool {
	if affinity == nil || affinity.NodeAffinity == nil || affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		return true
	}
	terms := affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
	if len(terms) == 0 {
		return true
	}
	for _, term := range terms {
		allowed := true
		for _, expression := range append(append([]corev1.NodeSelectorRequirement{}, term.MatchExpressions...), term.MatchFields...) {
			if expression.Key != corev1.LabelHostname && expression.Key != "metadata.name" {
				continue
			}
			switch expression.Operator {
			case corev1.NodeSelectorOpIn:
				allowed = allowed && containsString(expression.Values, nodeName)
			case corev1.NodeSelectorOpNotIn:
				allowed = allowed && !containsString(expression.Values, nodeName)
			case corev1.NodeSelectorOpDoesNotExist:
				allowed = false
			}
		}
		if allowed {
			return true
		}
	}
	return false
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (h *Handler) resolveAttachmentPath(ctx context.Context, cfg *appcfg.ApplicationConfig, attachment appv1alpha1.Attachment) (string, error) {
	return attachments.ResolvePath(ctx, h.ctrlClient, cfg, attachment)
}

func addMountToContainers(tpl *corev1.PodTemplateSpec, targets []string, mount corev1.VolumeMount) error {
	for _, target := range targets {
		container := findContainer(tpl, target)
		if container == nil {
			return fmt.Errorf("target container %s not found", target)
		}
		container.VolumeMounts = append(container.VolumeMounts, mount)
	}
	return nil
}

func findContainer(tpl *corev1.PodTemplateSpec, name string) *corev1.Container {
	for i := range tpl.Spec.Containers {
		if tpl.Spec.Containers[i].Name == name {
			return &tpl.Spec.Containers[i]
		}
	}
	return nil
}

func bluetoothAttachmentPermissions(attachments []appv1alpha1.Attachment) []string {
	unique := make(map[string]struct{})
	for _, attachment := range attachments {
		for _, permission := range attachment.Permissions {
			unique[permission] = struct{}{}
		}
	}
	result := make([]string, 0, len(unique))
	for permission := range unique {
		result = append(result, permission)
	}
	sort.Strings(result)
	return result
}

func injectBluetooth(tpl *corev1.PodTemplateSpec, targets, resources, adapters, permissions []string) error {
	image := os.Getenv("BLUEZ_DBUS_PROXY_IMAGE")
	if image == "" {
		return fmt.Errorf("BLUEZ_DBUS_PROXY_IMAGE is required when bluetooth is enabled")
	}
	socketType := corev1.HostPathSocket
	tokenExpirationSeconds := int64(600)
	tokenDefaultMode := int32(0444)
	tpl.Spec.Volumes = append(tpl.Spec.Volumes,
		corev1.Volume{Name: bluezVolumeName, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		corev1.Volume{Name: attachmentVolumePrefix + "bluez-host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/run/dbus/system_bus_socket", Type: &socketType}}},
		corev1.Volume{Name: attachmentVolumePrefix + "bluetooth-token", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
			DefaultMode: &tokenDefaultMode,
			Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
				Audience: "olares-bluetooth-gateway", ExpirationSeconds: &tokenExpirationSeconds, Path: "token",
			}}},
		}}},
	)
	tpl.Spec.Containers = append(tpl.Spec.Containers, corev1.Container{
		Name: bluezProxyContainerName, Image: image,
		Command: []string{"sh", "-ec"},
		Args:    []string{"umask 0000; exec xdg-dbus-proxy unix:path=/run/dbus/system_bus_socket /run/olares-bluez/system_bus_socket --filter --talk=org.bluez --talk=org.freedesktop.DBus"},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr.To(false),
			AppArmorProfile:          &corev1.AppArmorProfile{Type: corev1.AppArmorProfileTypeUnconfined},
			ReadOnlyRootFilesystem:   ptr.To(true),
			RunAsNonRoot:             ptr.To(false),
			RunAsUser:                ptr.To(int64(0)),
		},
		Env: []corev1.EnvVar{
			{Name: "OLARES_BLUETOOTH_RESOURCES", Value: strings.Join(resources, ",")},
			{Name: "OLARES_BLUETOOTH_ADAPTERS", Value: strings.Join(adapters, ",")},
			{Name: "OLARES_BLUETOOTH_PERMISSIONS", Value: strings.Join(permissions, ",")},
			{Name: "OLARES_BLUETOOTH_EVENT_URL", Value: "http://app-service.os-framework.svc:6755/app-service/internal/v1/bluetooth/session-events"},
			{Name: "OLARES_BLUETOOTH_TOKEN_FILE", Value: "/var/run/secrets/olares-bluetooth/token"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: attachmentVolumePrefix + "bluez-host", MountPath: "/run/dbus/system_bus_socket", ReadOnly: true},
			{Name: bluezVolumeName, MountPath: "/run/olares-bluez"},
			{Name: attachmentVolumePrefix + "bluetooth-token", MountPath: "/var/run/secrets/olares-bluetooth", ReadOnly: true},
		},
		StartupProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"test", "-S", "/run/olares-bluez/system_bus_socket"}}},
			PeriodSeconds:    1,
			FailureThreshold: 30,
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"test", "-S", "/run/olares-bluez/system_bus_socket"}}},
			PeriodSeconds:    5,
			FailureThreshold: 3,
		},
	})
	for _, target := range targets {
		container := findContainer(tpl, target)
		if container == nil {
			return fmt.Errorf("target container %s not found", target)
		}
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: bluezVolumeName, MountPath: "/run/olares-bluez"})
		container.Env = append(container.Env, corev1.EnvVar{Name: "DBUS_SYSTEM_BUS_ADDRESS", Value: "unix:path=/run/olares-bluez/system_bus_socket"})
	}
	return nil
}

func injectBluetoothAudio(tpl *corev1.PodTemplateSpec, targets []string) error {
	if len(targets) == 0 {
		return fmt.Errorf("Bluetooth audio permission requires device.bluetooth target containers")
	}
	image := os.Getenv("BLUETOOTH_AUDIO_PROXY_IMAGE")
	if image == "" {
		return fmt.Errorf("BLUETOOTH_AUDIO_PROXY_IMAGE is required when Bluetooth audio is enabled")
	}
	hostPathType := corev1.HostPathDirectory
	tpl.Spec.Volumes = append(tpl.Spec.Volumes,
		corev1.Volume{Name: audioVolumeName, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		corev1.Volume{Name: audioBrokerVolumeName, VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/run/olares-audio-broker", Type: &hostPathType}}},
		corev1.Volume{Name: audioProxyTmpVolumeName, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	)
	tpl.Spec.InitContainers = append(tpl.Spec.InitContainers, corev1.Container{
		Name:    audioProxyPrepareContainerName,
		Image:   image,
		Command: []string{"sh", "-ec"},
		Args:    []string{"chown 65532:65532 /tmp && chmod 0700 /tmp && chmod 0777 /run/olares-audio"},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr.To(false),
			ReadOnlyRootFilesystem:   ptr.To(true),
			RunAsNonRoot:             ptr.To(false),
			RunAsUser:                ptr.To(int64(0)),
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: audioVolumeName, MountPath: "/run/olares-audio"},
			{Name: audioProxyTmpVolumeName, MountPath: "/tmp"},
		},
	})
	tpl.Spec.Containers = append(tpl.Spec.Containers, corev1.Container{
		Name:  audioProxyContainerName,
		Image: image,
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr.To(false),
			ReadOnlyRootFilesystem:   ptr.To(true),
			RunAsNonRoot:             ptr.To(true),
			RunAsUser:                ptr.To(int64(65532)),
			RunAsGroup:               ptr.To(int64(65532)),
		},
		Env: []corev1.EnvVar{
			{Name: "AUDIO_BROKER_SOCKET", Value: "/run/olares-audio-broker/control.sock"},
			{Name: "AUDIO_PROXY_TOKEN_FILE", Value: "/var/run/secrets/olares-bluetooth/token"},
			{Name: "AUDIO_PROXY_RUNTIME_DIR", Value: "/run/olares-audio"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: audioVolumeName, MountPath: "/run/olares-audio"},
			{Name: audioBrokerVolumeName, MountPath: "/run/olares-audio-broker", ReadOnly: true},
			{Name: attachmentVolumePrefix + "bluetooth-token", MountPath: "/var/run/secrets/olares-bluetooth", ReadOnly: true},
			{Name: audioProxyTmpVolumeName, MountPath: "/tmp"},
		},
		StartupProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"sh", "-ec", "test -S /run/olares-audio/pulse/native && test -S /run/olares-audio-broker/control.sock"}}},
			PeriodSeconds:    1,
			FailureThreshold: 60,
		},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler:     corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"sh", "-ec", "test -S /run/olares-audio/pulse/native && test -S /run/olares-audio-broker/control.sock"}}},
			PeriodSeconds:    5,
			FailureThreshold: 3,
		},
	})
	for _, target := range targets {
		container := findContainer(tpl, target)
		if container == nil {
			return fmt.Errorf("target container %s not found", target)
		}
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{Name: audioVolumeName, MountPath: "/run/olares-audio"})
		container.Env = append(container.Env, corev1.EnvVar{Name: "PULSE_SERVER", Value: "unix:/run/olares-audio/pulse/native"})
	}
	return nil
}

func combineJSONPatches(first, second []byte) []byte {
	if len(first) == 0 || string(first) == "[]" {
		return second
	}
	if len(second) == 0 || string(second) == "[]" {
		return first
	}
	return append(append(append([]byte{}, first[:len(first)-1]...), ','), second[1:]...)
}
