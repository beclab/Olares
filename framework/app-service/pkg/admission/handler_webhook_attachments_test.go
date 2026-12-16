package admission

import (
	"context"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func environmentByName(values []corev1.EnvVar) map[string]string {
	result := make(map[string]string, len(values))
	for _, value := range values {
		result[value.Name] = value.Value
	}
	return result
}

func attachmentWebhookHandler(t *testing.T) *Handler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	bfl := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{
		Name: "bfl", Namespace: "user-space-alice", Annotations: map[string]string{constants.UserSpaceDirKey: "/olares/userspace/alice"},
	}}
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:        "node-a",
		Annotations: map[string]string{deviceInventoryAnnotation: `{"schemaVersion":1,"bluetooth":[{"uid":"p-1","resourceName":"devices.bytetrade.io/bluetooth-p-1","displayName":"USB Bluetooth Adapter","online":true,"selectable":true,"adapter":"hci1","address":"00:1A:7D:DA:71:13","accessMode":"shared"}]}`},
	}}
	return &Handler{ctrlClient: fake.NewClientBuilder().WithScheme(scheme).WithObjects(bfl, node).Build()}
}

func TestInjectAttachmentsTargetsDeclaredContainer(t *testing.T) {
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}, {Name: "sidecar"}}}}
	cfg := &appcfg.ApplicationConfig{AppName: "demo", OwnerName: "alice", WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{
			{Type: "folder", Containers: []string{"app"}},
			{Type: "device.video", Containers: []string{"app"}},
		}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{
		{Workload: "server", Type: "folder", Ref: "drive/Home/photos", Name: "photos"},
		{Workload: "server", Type: "device.video", Ref: "devices.bytetrade.io/video-v-1", Node: "node-a"},
	}}}
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("hostname selector=%q", got)
	}
	if len(tpl.Spec.Containers[0].VolumeMounts) != 1 || len(tpl.Spec.Containers[1].VolumeMounts) != 0 {
		t.Fatalf("folder leaked to non-target container: %#v", tpl.Spec.Containers)
	}
	deviceLimit := tpl.Spec.Containers[0].Resources.Limits["devices.bytetrade.io/video-v-1"]
	if deviceLimit.IsZero() {
		t.Fatal("device resource was not injected")
	}
	if len(tpl.Spec.SecurityContext.SupplementalGroups) != 1 || tpl.Spec.SecurityContext.SupplementalGroups[0] != deviceSupplementalGroups["device.video"] {
		t.Fatalf("supplemental groups=%v", tpl.Spec.SecurityContext.SupplementalGroups)
	}
	cleanupManagedAttachments(tpl, true)
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if len(tpl.Spec.Volumes) != 1 || len(tpl.Spec.Containers[0].VolumeMounts) != 1 || len(tpl.Spec.SecurityContext.SupplementalGroups) != 1 {
		t.Fatalf("repeated injection was not idempotent: %#v", tpl.Spec)
	}
}

func TestCleanupManagedAttachmentsRestoresOriginalHostnameSelector(t *testing.T) {
	tpl := &corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{
			NodeSelector: map[string]string{
				corev1.LabelHostname:          "node-a",
				"topology.kubernetes.io/zone": "zone-a",
			},
			Containers: []corev1.Container{{Name: "app"}},
		},
	}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "device.serial", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{
		{Workload: "server", Type: "device.serial", Ref: "devices.bytetrade.io/serial-s-1", Node: "node-a"},
	}}}

	if err := (&Handler{}).injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if tpl.Annotations[attachmentHostnameSelectorAnnotation] == "" {
		t.Fatal("hostname selector ownership was not recorded")
	}
	cleanupManagedAttachments(tpl, true)

	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("manifest hostname selector=%q, want node-a", got)
	}
	if got := tpl.Spec.NodeSelector["topology.kubernetes.io/zone"]; got != "zone-a" {
		t.Fatalf("unmanaged selector=%q, want zone-a", got)
	}
	if _, exists := tpl.Annotations[attachmentHostnameSelectorAnnotation]; exists {
		t.Fatal("hostname selector ownership marker was not cleaned up")
	}
}

func TestCleanupManagedAttachmentsRemovesInjectedHostnameSelector(t *testing.T) {
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "device.serial", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{
		{Workload: "server", Type: "device.serial", Ref: "devices.bytetrade.io/serial-s-1", Node: "node-a"},
	}}}

	if err := (&Handler{}).injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	cleanupManagedAttachments(tpl, true)

	if _, exists := tpl.Spec.NodeSelector[corev1.LabelHostname]; exists {
		t.Fatalf("attachment-injected hostname selector was retained: %#v", tpl.Spec.NodeSelector)
	}
}

func TestCleanupManagedAttachmentsPreservesExternallyChangedHostnameSelector(t *testing.T) {
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "device.serial", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{
		{Workload: "server", Type: "device.serial", Ref: "devices.bytetrade.io/serial-s-1", Node: "node-a"},
	}}}

	if err := (&Handler{}).injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	tpl.Spec.NodeSelector[corev1.LabelHostname] = "node-b"
	cleanupManagedAttachments(tpl, true)

	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-b" {
		t.Fatalf("externally changed hostname selector=%q, want node-b", got)
	}
}

func TestCleanupManagedAttachmentsPreservesLegacyUnknownHostnameSelector(t *testing.T) {
	tpl := &corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{attachmentInjectedAnnotation: "true"}},
		Spec: corev1.PodSpec{
			NodeSelector: map[string]string{corev1.LabelHostname: "node-a"},
			Containers:   []corev1.Container{{Name: "app"}},
		},
	}

	cleanupManagedAttachments(tpl, true)

	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("legacy hostname selector=%q, want node-a", got)
	}
}

func TestInjectExternalFolderPinsNodeWithoutLocalPathCheck(t *testing.T) {
	t.Setenv("SHARED_LIB_PATH", "/olares/share")
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "folder", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{
		{Workload: "server", Type: "folder", Ref: "external/node-a/usb/photos", Name: "photos", Node: "node-a"},
	}}}

	if err := (&Handler{}).injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("hostname selector=%q", got)
	}
	if len(tpl.Spec.Volumes) != 1 || tpl.Spec.Volumes[0].HostPath == nil || tpl.Spec.Volumes[0].HostPath.Path != "/olares/share/usb/photos" {
		t.Fatalf("external folder hostPath=%#v", tpl.Spec.Volumes)
	}
}

func TestInjectAttachmentsUsesDeviceClassSupplementalGroups(t *testing.T) {
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		Containers:      []corev1.Container{{Name: "app"}},
		SecurityContext: &corev1.PodSecurityContext{SupplementalGroups: []int64{1234}},
	}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{
			{Type: "device.serial", Containers: []string{"app"}},
			{Type: "device.audio", Containers: []string{"app"}},
			{Type: "device.video", Containers: []string{"app"}},
			{Type: "device.hid", Containers: []string{"app"}},
		}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{
		{Workload: "server", Type: "device.serial", Ref: "devices.bytetrade.io/serial-s-1", Node: "node-a"},
		{Workload: "server", Type: "device.audio", Ref: "devices.bytetrade.io/audio-s-1", Node: "node-a"},
		{Workload: "server", Type: "device.video", Ref: "devices.bytetrade.io/video-s-1", Node: "node-a"},
		{Workload: "server", Type: "device.hid", Ref: "devices.bytetrade.io/hid-s-1", Node: "node-a"},
	}}}

	cleanupManagedAttachments(tpl, true)
	if err := (&Handler{}).injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	want := []int64{1234, 20, 29, 44}
	if len(tpl.Spec.SecurityContext.SupplementalGroups) != len(want) {
		t.Fatalf("supplemental groups=%v, want %v", tpl.Spec.SecurityContext.SupplementalGroups, want)
	}
	for i := range want {
		if tpl.Spec.SecurityContext.SupplementalGroups[i] != want[i] {
			t.Fatalf("supplemental groups=%v, want %v", tpl.Spec.SecurityContext.SupplementalGroups, want)
		}
	}
	if got := tpl.Annotations[attachmentGroupsAnnotation]; got != "20,29,44" {
		t.Fatalf("injected groups annotation=%q", got)
	}
	cleanupManagedAttachments(tpl, true)
	if len(tpl.Spec.SecurityContext.SupplementalGroups) != 1 || tpl.Spec.SecurityContext.SupplementalGroups[0] != 1234 {
		t.Fatalf("cleanup removed an unmanaged group or retained managed groups: %v", tpl.Spec.SecurityContext.SupplementalGroups)
	}
}

func TestInjectBluetoothHidesHostBusFromApplication(t *testing.T) {
	t.Setenv("BLUEZ_DBUS_PROXY_IMAGE", "example/bluez-proxy:test")
	t.Setenv("BLUETOOTH_AUDIO_PROXY_IMAGE", "example/audio-proxy:test")
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}, {Name: "other"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{
			{Type: "device.bluetooth", Containers: []string{"app"}},
		}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{{
		Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a",
		Permissions: []string{appv1alpha1.AttachmentPermissionAudioCapture},
	}}}}
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("hostname selector=%q, want node-a", got)
	}
	if len(tpl.Spec.Containers) != 4 || tpl.Spec.Containers[2].Name != bluezProxyContainerName || tpl.Spec.Containers[3].Name != audioProxyContainerName {
		t.Fatalf("bluez proxy not injected: %#v", tpl.Spec.Containers)
	}
	if len(tpl.Spec.InitContainers) != 1 || tpl.Spec.InitContainers[0].Name != audioProxyPrepareContainerName {
		t.Fatalf("Bluetooth audio preparation contract=%#v", tpl.Spec.InitContainers)
	}
	if len(tpl.Spec.Containers[0].VolumeMounts) != 2 || tpl.Spec.Containers[0].VolumeMounts[0].Name != bluezVolumeName || tpl.Spec.Containers[0].VolumeMounts[1].Name != audioVolumeName {
		t.Fatal("target container did not receive filtered Bluetooth sockets")
	}
	if len(tpl.Spec.Containers[1].VolumeMounts) != 0 {
		t.Fatal("bluetooth socket leaked to non-target container")
	}
	proxy := tpl.Spec.Containers[2]
	if len(proxy.Command) != 0 || len(proxy.Args) != 0 {
		t.Fatalf("bluez proxy must use the image entrypoint: command=%v args=%v", proxy.Command, proxy.Args)
	}
	if len(tpl.Spec.Containers[0].Resources.Limits) != 0 {
		t.Fatalf("Bluetooth attachment injected unexpected extended resources: %#v", tpl.Spec.Containers[0].Resources.Limits)
	}
	proxyEnv := map[string]string{}
	for _, env := range proxy.Env {
		proxyEnv[env.Name] = env.Value
	}
	if proxyEnv["OLARES_BLUETOOTH_RESOURCES"] != "devices.bytetrade.io/bluetooth-p-1" || proxyEnv["OLARES_BLUETOOTH_ADAPTERS"] != "hci1" {
		t.Fatalf("Bluetooth selection metadata=%#v", proxyEnv)
	}
	if proxyEnv["OLARES_BLUETOOTH_PERMISSIONS"] != "audio.capture" {
		t.Fatalf("Bluetooth permissions=%q", proxyEnv["OLARES_BLUETOOTH_PERMISSIONS"])
	}
	if proxyEnv["DEVICE_ACCESS_AGENT_SOCKET"] != "/run/olares-device-access/agent.sock" || proxyEnv["DEVICE_ACCESS_TOKEN_FILE"] != "/var/run/secrets/olares-device-access/token" {
		t.Fatalf("Bluetooth device access environment=%#v", proxyEnv)
	}
	if _, exists := proxyEnv["OLARES_BLUETOOTH_EVENT_URL"]; exists {
		t.Fatalf("Bluetooth proxy still has legacy app-service URL=%#v", proxyEnv)
	}
	if proxy.SecurityContext == nil || proxy.SecurityContext.RunAsUser == nil || *proxy.SecurityContext.RunAsUser != 0 {
		t.Fatalf("bluez proxy must run as uid 0 for system D-Bus EXTERNAL authentication: %#v", proxy.SecurityContext)
	}
	if proxy.SecurityContext.RunAsNonRoot == nil || *proxy.SecurityContext.RunAsNonRoot {
		t.Fatalf("bluez proxy must allow uid 0: %#v", proxy.SecurityContext)
	}
	if proxy.SecurityContext.AppArmorProfile == nil || proxy.SecurityContext.AppArmorProfile.Type != corev1.AppArmorProfileTypeUnconfined {
		t.Fatalf("bluez proxy must be unconfined so the host system bus accepts D-Bus calls: %#v", proxy.SecurityContext)
	}
	if proxy.StartupProbe == nil || proxy.ReadinessProbe == nil {
		t.Fatal("bluez proxy must have startup and readiness probes")
	}
	audioProxy := tpl.Spec.Containers[3]
	if audioProxy.SecurityContext == nil || audioProxy.SecurityContext.RunAsNonRoot == nil || !*audioProxy.SecurityContext.RunAsNonRoot {
		t.Fatalf("audio proxy must be non-root: %#v", audioProxy.SecurityContext)
	}
	if audioProxy.StartupProbe == nil || audioProxy.StartupProbe.Exec == nil || len(audioProxy.VolumeMounts) != 5 {
		t.Fatalf("audio proxy runtime contract=%#v", audioProxy)
	}
	if audioProxy.ReadinessProbe != nil {
		t.Fatalf("audio proxy must not gate Pod readiness: %#v", audioProxy.ReadinessProbe)
	}
	if probe := strings.Join(audioProxy.StartupProbe.Exec.Command, " "); strings.Contains(probe, "olares-audio-broker") {
		t.Fatalf("audio proxy startup must not depend on the host broker: %q", probe)
	}
	for _, volume := range tpl.Spec.Volumes {
		if volume.Name != audioBrokerVolumeName {
			continue
		}
		if volume.HostPath == nil || volume.HostPath.Type == nil || *volume.HostPath.Type != corev1.HostPathDirectoryOrCreate {
			t.Fatalf("audio broker volume must not require the broker directory to exist: %#v", volume)
		}
	}
	appEnv := map[string]string{}
	for _, env := range tpl.Spec.Containers[0].Env {
		appEnv[env.Name] = env.Value
	}
	if appEnv["PULSE_SERVER"] != "unix:/run/olares-audio/pulse/native" {
		t.Fatalf("PULSE_SERVER=%q", appEnv["PULSE_SERVER"])
	}
	if len(proxy.VolumeMounts) != 4 || proxy.VolumeMounts[0].Name != attachmentVolumePrefix+"bluez-host" {
		t.Fatal("raw system bus must only be mounted into the bluez proxy")
	}
	var deviceAccessTokenVolume *corev1.Volume
	for i := range tpl.Spec.Volumes {
		if tpl.Spec.Volumes[i].Name == deviceAccessTokenVolumeName {
			deviceAccessTokenVolume = &tpl.Spec.Volumes[i]
		}
	}
	if deviceAccessTokenVolume == nil || deviceAccessTokenVolume.Projected == nil || len(deviceAccessTokenVolume.Projected.Sources) != 1 {
		t.Fatalf("projected device access token was not injected: %#v", deviceAccessTokenVolume)
	}
	if got := deviceAccessTokenVolume.Projected.Sources[0].ServiceAccountToken.Audience; got != "olares-device-access" {
		t.Fatalf("device access token audience=%q", got)
	}
	audioProxyEnv := environmentByName(audioProxy.Env)
	if audioProxyEnv["DEVICE_ACCESS_AGENT_SOCKET"] != "/run/olares-device-access/agent.sock" {
		t.Fatalf("audio proxy device access environment=%#v", audioProxyEnv)
	}
	if _, exists := audioProxyEnv["AUDIO_PROXY_TOKEN_FILE"]; exists {
		t.Fatalf("agent-mode audio proxy still has legacy token environment=%#v", audioProxyEnv)
	}
	cleanupManagedAttachments(tpl, true)
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if len(tpl.Spec.Containers) != 4 || len(tpl.Spec.InitContainers) != 1 || len(tpl.Spec.Volumes) != 7 || len(tpl.Spec.Containers[0].VolumeMounts) != 2 {
		t.Fatalf("repeated Bluetooth injection was not idempotent: %#v", tpl.Spec)
	}
}

func TestInjectBluetoothAudioUsesExplicitAudioTargets(t *testing.T) {
	t.Setenv("BLUEZ_DBUS_PROXY_IMAGE", "example/bluez-proxy:test")
	t.Setenv("BLUETOOTH_AUDIO_PROXY_IMAGE", "example/audio-proxy:test")
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "bluetooth-app"}, {Name: "audio-app"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{
			{Type: "device.bluetooth", Containers: []string{"bluetooth-app"}},
			{Type: "device.audio", Containers: []string{"audio-app"}},
		}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{{
		Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a",
		Permissions: []string{appv1alpha1.AttachmentPermissionAudioPlayback},
	}}}}
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	environment := func(container corev1.Container) map[string]string {
		result := make(map[string]string, len(container.Env))
		for _, variable := range container.Env {
			result[variable.Name] = variable.Value
		}
		return result
	}
	bluetoothEnv := environment(tpl.Spec.Containers[0])
	audioEnv := environment(tpl.Spec.Containers[1])
	if bluetoothEnv["DBUS_SYSTEM_BUS_ADDRESS"] == "" || bluetoothEnv["PULSE_SERVER"] != "" {
		t.Fatalf("Bluetooth target environment=%#v", bluetoothEnv)
	}
	if audioEnv["PULSE_SERVER"] != "unix:/run/olares-audio/pulse/native" || audioEnv["DBUS_SYSTEM_BUS_ADDRESS"] != "" {
		t.Fatalf("audio target environment=%#v", audioEnv)
	}
}

func TestInjectBluetoothWithoutAudioPermissionOmitsAudioProxy(t *testing.T) {
	t.Setenv("BLUEZ_DBUS_PROXY_IMAGE", "example/bluez-proxy:test")
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "device.bluetooth", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{{
		Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a",
	}}}}
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if len(tpl.Spec.InitContainers) != 0 || len(tpl.Spec.Containers) != 2 || len(tpl.Spec.Volumes) != 4 {
		t.Fatalf("audio runtime leaked into adapter-only grant: %#v", tpl.Spec)
	}
	for _, env := range tpl.Spec.Containers[0].Env {
		if env.Name == "PULSE_SERVER" {
			t.Fatal("PULSE_SERVER was injected without audio permission")
		}
	}
}

func TestRequiredAffinityAllowsHostname(t *testing.T) {
	affinity := &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{
		{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: corev1.LabelHostname, Operator: corev1.NodeSelectorOpIn, Values: []string{"node-a"}}}},
	}}}}
	if !requiredAffinityAllowsHostname(affinity, "node-a") || requiredAffinityAllowsHostname(affinity, "node-b") {
		t.Fatal("hostname affinity compatibility was evaluated incorrectly")
	}
}
