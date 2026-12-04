package admission

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/attachments"
	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
	"github.com/beclab/Olares/framework/app-service/pkg/deviceinventory"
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
	bluetoothAudioVolumeName             = attachmentVolumePrefix + "bt-audio"
	bluezVolumeName                      = "olares-bluez"
	bluezProxyContainerName              = bluetoothaudio.BlueZProxyName
	bluezControlAdaptersEnv              = "OLARES_BLUETOOTH_CONTROL_ADAPTERS"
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
	if err := restoreAttachmentOwnership(req, tpl); err != nil {
		return nil, err
	}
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

func restoreAttachmentOwnership(req *admissionv1.AdmissionRequest, tpl *corev1.PodTemplateSpec) error {
	if req.Operation != admissionv1.Update || len(req.OldObject.Raw) == 0 || tpl.Annotations[attachmentInjectedAnnotation] == "true" {
		return nil
	}
	var previous struct {
		Spec struct {
			Template struct {
				Metadata struct {
					Annotations map[string]string `json:"annotations"`
				} `json:"metadata"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(req.OldObject.Raw, &previous); err != nil {
		return fmt.Errorf("decode previous attachment ownership of %s: %w", req.Name, err)
	}
	annotations := previous.Spec.Template.Metadata.Annotations
	if annotations[attachmentInjectedAnnotation] != "true" {
		return nil
	}
	// An update can replace the annotation map while preserving injected lists.
	// Use the last admitted ownership records to clean and reconcile those lists.
	if tpl.Annotations == nil {
		tpl.Annotations = make(map[string]string)
	}
	for _, key := range []string{attachmentInjectedAnnotation, attachmentGroupsAnnotation, attachmentHostnameSelectorAnnotation} {
		if value, exists := annotations[key]; exists {
			tpl.Annotations[key] = value
		}
	}
	return nil
}

func cleanupManagedAttachments(tpl *corev1.PodTemplateSpec, managedBefore bool) {
	restoreManagedHostnameSelector(tpl)
	delete(tpl.Annotations, bluetoothaudio.GrantsKey)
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
	containers := tpl.Spec.Containers[:0]
	for _, container := range tpl.Spec.Containers {
		if container.Name == bluezProxyContainerName {
			continue
		}
		mounts := container.VolumeMounts[:0]
		hadAudio, hadBluez := false, false
		for _, mount := range container.VolumeMounts {
			hadAudio = hadAudio || mount.Name == bluetoothAudioVolumeName
			hadBluez = hadBluez || mount.Name == bluezVolumeName
			if strings.HasPrefix(mount.Name, attachmentVolumePrefix) || mount.Name == bluezVolumeName {
				continue
			}
			mounts = append(mounts, mount)
		}
		container.VolumeMounts = mounts
		envs := container.Env[:0]
		for _, env := range container.Env {
			if env.Name == "DBUS_SYSTEM_BUS_ADDRESS" || (hadAudio && bluetoothAudioEnv(env.Name)) || (hadBluez && env.Name == bluezControlAdaptersEnv) {
				continue
			}
			envs = append(envs, env)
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
	for _, capability := range appcfg.AttachmentCapabilities(option) {
		capabilities[capability.Type] = capability.Containers
	}
	var nodeName string
	deviceAttached := false
	deviceGroups := make(map[int64]struct{})
	var bluetoothAttachments []appv1alpha1.Attachment
	var bluetoothAudioAccess []bluetoothaudio.Access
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
		if bluetoothaudio.IsCapability(attachment.Type) {
			bluetoothAudioAccess = append(bluetoothAudioAccess, bluetoothaudio.Access{Type: attachment.Type, Ref: attachment.Ref})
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
	if len(bluetoothAudioAccess) > 0 {
		targets := capabilities["device.audio"]
		if len(targets) != 1 {
			return fmt.Errorf("Bluetooth audio must target exactly one container")
		}
		if err := injectBluetoothAudio(tpl, bluetoothaudio.Grant{
			ApplicationUID: string(application.UID), Workload: workload, Container: targets[0],
			Node: nodeName, Access: bluetoothAudioAccess,
		}); err != nil {
			return err
		}
	}
	if len(bluetoothAttachments) > 0 {
		node, err := h.attachmentNode(ctx, nodeName)
		if err != nil {
			return err
		}
		resources, adapters := bluetoothSelectionMetadata(node, bluetoothAttachments)
		_, audioWorkload := capabilities[bluetoothaudio.Capture]
		controlsOnly := audioWorkload || node.Labels[bluetoothaudio.EnabledNodeLabel] == bluetoothaudio.EnabledNodeValue
		if err := injectBluetooth(tpl, capabilities["device.bluetooth"], resources, adapters, controlsOnly); err != nil {
			return err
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

func (h *Handler) attachmentNode(ctx context.Context, nodeName string) (*corev1.Node, error) {
	if nodeName == "" || h.ctrlClient == nil {
		return nil, fmt.Errorf("cannot verify Bluetooth policy without an attachment node")
	}
	var node corev1.Node
	if err := h.ctrlClient.Get(ctx, types.NamespacedName{Name: nodeName}, &node); err != nil {
		return nil, fmt.Errorf("verify Bluetooth policy for node %s: %w", nodeName, err)
	}
	return &node, nil
}

func bluetoothSelectionMetadata(node *corev1.Node, attachments []appv1alpha1.Attachment) (resources, adapters []string) {
	var inventory nodeDeviceInventory
	_ = json.Unmarshal([]byte(node.Annotations[deviceInventoryAnnotation]), &inventory)
	adapterByResource := make(map[string]string, len(inventory.Bluetooth))
	for _, item := range inventory.Bluetooth {
		adapterByResource[item.ResourceName] = item.Adapter
	}
	selectedResources := make(map[string]struct{}, len(attachments))
	for _, attachment := range attachments {
		selectedResources[attachment.Ref] = struct{}{}
	}
	for resource := range selectedResources {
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

// A controller can recreate a Pod from a template admitted before node opt-in.
// Deny that stale broad proxy when the current template policy would restrict it.
func (h *Handler) validateLegacyBluetoothPod(ctx context.Context, spec *corev1.PodSpec) error {
	if !bluetoothaudio.HasUnscopedBlueZProxy(spec) {
		return nil
	}
	nodeName := spec.NodeName
	if nodeName == "" {
		nodeName = spec.NodeSelector[corev1.LabelHostname]
	}
	node, err := h.attachmentNode(ctx, nodeName)
	if err != nil {
		return err
	}
	if node.Labels[bluetoothaudio.EnabledNodeLabel] == bluetoothaudio.EnabledNodeValue {
		return fmt.Errorf("unscoped BlueZ proxy is disabled on node %s with isolated Bluetooth audio; reapply the Bluetooth workload attachment", nodeName)
	}
	return nil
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

func bluetoothAudioEnv(name string) bool {
	return name == "PIPEWIRE_RUNTIME_DIR" || name == "PIPEWIRE_REMOTE"
}

func injectBluetoothAudio(tpl *corev1.PodTemplateSpec, grant bluetoothaudio.Grant) error {
	container := findContainer(tpl, grant.Container)
	if container == nil {
		return fmt.Errorf("target container %s not found", grant.Container)
	}
	if tpl.Spec.HostNetwork || tpl.Spec.HostPID || ptr.Deref(tpl.Spec.ShareProcessNamespace, false) {
		return fmt.Errorf("Bluetooth audio requires isolated network and process namespaces")
	}
	for _, group := range [][]corev1.Container{tpl.Spec.Containers, tpl.Spec.InitContainers} {
		for _, c := range group {
			if c.SecurityContext != nil && ptr.Deref(c.SecurityContext.Privileged, false) {
				return fmt.Errorf("container %s cannot use privileged mode with isolated Bluetooth audio", c.Name)
			}
			for _, mount := range c.VolumeMounts {
				if mount.Name == bluetoothAudioVolumeName || mount.MountPath == bluetoothaudio.MountPath {
					return fmt.Errorf("container %s already uses the Bluetooth audio volume or mount path", c.Name)
				}
			}
		}
	}
	for _, env := range container.Env {
		if bluetoothAudioEnv(env.Name) {
			return fmt.Errorf("container %s already sets reserved Bluetooth audio variable %s", container.Name, env.Name)
		}
	}
	for _, volume := range tpl.Spec.Volumes {
		if volume.Name == bluetoothAudioVolumeName {
			return fmt.Errorf("Bluetooth audio volume name is reserved")
		}
	}
	directory, err := grant.SocketDirectory()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal([]bluetoothaudio.Grant{grant})
	if err != nil {
		return err
	}
	// The node provider must create the grant directory. A missing provider
	// leaves the pod's volume unavailable rather than exposing the host graph.
	tpl.Spec.Volumes = append(tpl.Spec.Volumes, corev1.Volume{
		Name: bluetoothAudioVolumeName,
		VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{
			Path: directory, Type: ptr.To(corev1.HostPathDirectory),
		}},
	})
	container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{
		Name: bluetoothAudioVolumeName, MountPath: bluetoothaudio.MountPath, ReadOnly: true,
	})
	container.Env = append(container.Env,
		corev1.EnvVar{Name: "PIPEWIRE_RUNTIME_DIR", Value: bluetoothaudio.MountPath},
		corev1.EnvVar{Name: "PIPEWIRE_REMOTE", Value: bluetoothaudio.Remote},
	)
	if tpl.Annotations == nil {
		tpl.Annotations = map[string]string{}
	}
	tpl.Annotations[bluetoothaudio.GrantsKey] = string(encoded)
	return nil
}

var adapterNamePattern = regexp.MustCompile(`^hci[0-9]+$`)

func bluezProxyArgs(adapters []string, controlsOnly bool) []string {
	args := []string{"umask 0000; exec xdg-dbus-proxy unix:path=/run/dbus/system_bus_socket /run/olares-bluez/system_bus_socket --filter \"$@\"", bluezProxyContainerName}
	if !controlsOnly {
		return append(args, "--talk=org.bluez", "--talk=org.freedesktop.DBus")
	}
	// Methods returning transport descriptors and profile registrations stay
	// out of the allowlist. Associate radio controls with the selected adapter.
	args = append(args,
		"--call=org.bluez=org.freedesktop.DBus.ObjectManager.GetManagedObjects@/",
		"--call=org.bluez=org.bluez.AgentManager1.RegisterAgent@/org/bluez",
		"--call=org.bluez=org.bluez.AgentManager1.UnregisterAgent@/org/bluez",
		"--broadcast=org.bluez=org.freedesktop.DBus.ObjectManager.*@/",
	)
	for _, adapter := range adapters {
		if !adapterNamePattern.MatchString(adapter) {
			continue
		}
		path := "/org/bluez/" + adapter
		for _, method := range []string{"StartDiscovery", "SetDiscoveryFilter", "StopDiscovery"} {
			args = append(args, "--call=org.bluez=org.bluez.Adapter1."+method+"@"+path)
		}
		for _, method := range []string{"org.bluez.Device1.Pair", "org.bluez.Device1.Connect", "org.bluez.GattCharacteristic1.ReadValue", "org.freedesktop.DBus.Properties.Get", "org.freedesktop.DBus.Properties.GetAll"} {
			args = append(args, "--call=org.bluez="+method+"@"+path+"/*")
		}
		args = append(args, "--broadcast=org.bluez=org.freedesktop.DBus.Properties.PropertiesChanged@"+path+"/*")
	}
	return args
}

func injectBluetooth(tpl *corev1.PodTemplateSpec, targets, resources, adapters []string, controlsOnly bool) error {
	image := os.Getenv("BLUEZ_DBUS_PROXY_IMAGE")
	if image == "" {
		return fmt.Errorf("BLUEZ_DBUS_PROXY_IMAGE is required when bluetooth is enabled")
	}
	socketType := corev1.HostPathSocket
	tpl.Spec.Volumes = append(tpl.Spec.Volumes,
		corev1.Volume{Name: bluezVolumeName, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		corev1.Volume{Name: attachmentVolumePrefix + "bluez-host", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/run/dbus/system_bus_socket", Type: &socketType}}},
	)
	tpl.Spec.Containers = append(tpl.Spec.Containers, corev1.Container{
		Name: bluezProxyContainerName, Image: image,
		Command: []string{"sh", "-ec"},
		Args:    bluezProxyArgs(adapters, controlsOnly),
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
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: attachmentVolumePrefix + "bluez-host", MountPath: "/run/dbus/system_bus_socket", ReadOnly: true},
			{Name: bluezVolumeName, MountPath: "/run/olares-bluez"},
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
		if controlsOnly {
			container.Env = append(container.Env, corev1.EnvVar{Name: bluezControlAdaptersEnv, Value: strings.Join(adapters, ",")})
		}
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
