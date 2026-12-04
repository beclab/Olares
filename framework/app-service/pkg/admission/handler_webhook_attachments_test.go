package admission

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/bluetoothaudio"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admission/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func attachmentWebhookHandler(t *testing.T) *Handler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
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

func TestAttachmentUpdateRestoresOwnershipFromOldObject(t *testing.T) {
	t.Setenv("BLUEZ_DBUS_PROXY_IMAGE", "example/bluez-proxy:test")
	for _, test := range []struct {
		name   string
		revoke bool
	}{
		{name: "reapply attachments"},
		{name: "remove revoked attachments", revoke: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			handler := attachmentWebhookHandler(t)
			const namespace = "test-ns"
			const name = "server"
			cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
				name: {Allow: []appcfg.WorkloadCapability{
					{Type: "device.bluetooth", Containers: []string{"app"}},
					{Type: "device.audio", Containers: []string{"app"}},
					{Type: "device.serial", Containers: []string{"app"}},
				}},
			}}
			application := &appv1alpha1.Application{
				ObjectMeta: metav1.ObjectMeta{Name: "test-app", UID: "test-app-uid"},
				Spec: appv1alpha1.ApplicationSpec{Namespace: namespace, Attachments: []appv1alpha1.Attachment{
					{Workload: name, Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a"},
					{Workload: name, Type: bluetoothaudio.Playback, Ref: "headset-one", Node: "node-a"},
					{Workload: name, Type: "device.serial", Ref: "devices.bytetrade.io/serial-s-1", Node: "node-a"},
				}},
			}
			original := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"checksum/config": "old"}},
				Spec: corev1.PodSpec{
					Containers:      []corev1.Container{{Name: "app", Image: "example/app:old"}},
					SecurityContext: &corev1.PodSecurityContext{SupplementalGroups: []int64{1234}},
				},
			}}}
			live := original.DeepCopy()
			require.NoError(t, handler.injectAttachments(ctx, &live.Spec.Template, name, cfg, application))
			incoming := live.DeepCopy()
			incoming.Spec.Template.Annotations = map[string]string{"deployment-note": "updated"}
			incoming.Spec.Template.Spec.Containers[0].Image = "example/app:new"

			if test.revoke {
				application.Spec.Attachments = nil
			}
			require.NoError(t, handler.ctrlClient.Create(ctx, application))
			oldRaw, err := json.Marshal(live)
			require.NoError(t, err)
			incomingRaw, err := json.Marshal(incoming)
			require.NoError(t, err)
			req := &admissionv1.AdmissionRequest{
				Operation: admissionv1.Update,
				Kind:      metav1.GroupVersionKind{Kind: deployment},
				Name:      name,
				Namespace: namespace,
				OldObject: runtime.RawExtension{Raw: oldRaw},
				Object:    runtime.RawExtension{Raw: incomingRaw},
			}
			patch, err := handler.createAttachmentPatch(ctx, req, &incoming.Spec.Template, cfg)
			require.NoError(t, err)
			operations, err := jsonpatch.DecodePatch(patch)
			require.NoError(t, err)
			result, err := operations.Apply(incomingRaw)
			require.NoError(t, err)

			original.Spec.Template.Annotations = map[string]string{"deployment-note": "updated"}
			original.Spec.Template.Spec.Containers[0].Image = "example/app:new"
			require.NoError(t, handler.injectAttachments(ctx, &original.Spec.Template, name, cfg, application))
			expected, err := json.Marshal(original)
			require.NoError(t, err)
			require.JSONEq(t, string(expected), string(result))
		})
	}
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
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}, {Name: "other"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "device.bluetooth", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{Attachments: []appv1alpha1.Attachment{{
		Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a",
	}}}}
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("hostname selector=%q, want node-a", got)
	}
	if len(tpl.Spec.Containers) != 3 || tpl.Spec.Containers[2].Name != bluezProxyContainerName {
		t.Fatalf("bluez proxy not injected: %#v", tpl.Spec.Containers)
	}
	if len(tpl.Spec.InitContainers) != 0 {
		t.Fatalf("bluetooth injection added unexpected init containers: %#v", tpl.Spec.InitContainers)
	}
	if len(tpl.Spec.Containers[0].VolumeMounts) != 1 || tpl.Spec.Containers[0].VolumeMounts[0].Name != bluezVolumeName {
		t.Fatal("target container did not receive filtered socket")
	}
	if len(tpl.Spec.Containers[1].VolumeMounts) != 0 {
		t.Fatal("bluetooth socket leaked to non-target container")
	}
	proxy := tpl.Spec.Containers[2]
	if len(tpl.Spec.Containers[0].Resources.Limits) != 0 {
		t.Fatalf("Bluetooth attachment injected an extended resource: %#v", tpl.Spec.Containers[0].Resources.Limits)
	}
	proxyEnv := map[string]string{}
	for _, env := range proxy.Env {
		proxyEnv[env.Name] = env.Value
	}
	if proxyEnv["OLARES_BLUETOOTH_RESOURCES"] != "devices.bytetrade.io/bluetooth-p-1" || proxyEnv["OLARES_BLUETOOTH_ADAPTERS"] != "hci1" {
		t.Fatalf("Bluetooth selection metadata=%#v", proxyEnv)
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
	if len(proxy.VolumeMounts) != 2 || proxy.VolumeMounts[0].Name != attachmentVolumePrefix+"bluez-host" {
		t.Fatal("raw system bus must only be mounted into the bluez proxy")
	}
	cleanupManagedAttachments(tpl, true)
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if len(tpl.Spec.Containers) != 3 || len(tpl.Spec.Volumes) != 2 || len(tpl.Spec.Containers[0].VolumeMounts) != 1 {
		t.Fatalf("repeated Bluetooth injection was not idempotent: %#v", tpl.Spec)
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

func TestInjectBluetoothAudioScopedEndpoint(t *testing.T) {
	t.Setenv("BLUEZ_DBUS_PROXY_IMAGE", "example/bluez-proxy:test")
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}, {Name: "other"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{
			{Type: "device.bluetooth", Containers: []string{"app"}}, {Type: "device.audio", Containers: []string{"app"}},
		}},
	}}
	application := &appv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{UID: "test-app-uid"}, Spec: appv1alpha1.ApplicationSpec{
		Attachments: []appv1alpha1.Attachment{
			{Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a"},
			{Workload: "server", Type: bluetoothaudio.Playback, Ref: "headset-one", Node: "node-a"},
		},
	}}
	if err := handler.injectAttachments(context.Background(), tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if got := tpl.Spec.NodeSelector[corev1.LabelHostname]; got != "node-a" {
		t.Fatalf("hostname selector=%q, want node-a", got)
	}
	var grants []bluetoothaudio.Grant
	if err := json.Unmarshal([]byte(tpl.Annotations[bluetoothaudio.GrantsKey]), &grants); err != nil || len(grants) != 1 {
		t.Fatalf("expected one admitted grant: %#v, %v", grants, err)
	}
	grant := grants[0]
	if grant.ApplicationUID != "test-app-uid" || grant.Container != "app" || len(grant.Access) != 1 || grant.Access[0].Type != bluetoothaudio.Playback {
		t.Fatalf("unexpected Bluetooth audio scope: %#v", grant)
	}
	directory, err := grant.SocketDirectory()
	if err != nil || tpl.Spec.Volumes[0].HostPath.Path != directory {
		t.Fatalf("unexpected host path: %#v, %v", tpl.Spec.Volumes, err)
	}
	if len(tpl.Spec.Containers[0].VolumeMounts) != 2 || !tpl.Spec.Containers[0].VolumeMounts[0].ReadOnly || tpl.Spec.Containers[0].VolumeMounts[0].MountPath != bluetoothaudio.MountPath {
		t.Fatalf("app did not receive isolated mount: %#v", tpl.Spec.Containers[0].VolumeMounts)
	}
	if len(tpl.Spec.Containers[1].VolumeMounts) != 0 {
		t.Fatal("Bluetooth audio mount reached undeclared container")
	}
	vars := make(map[string]string)
	for _, env := range tpl.Spec.Containers[0].Env {
		vars[env.Name] = env.Value
	}
	if vars["PIPEWIRE_RUNTIME_DIR"] != bluetoothaudio.MountPath || vars["PIPEWIRE_REMOTE"] != bluetoothaudio.Remote || vars[bluezControlAdaptersEnv] != "hci1" {
		t.Fatalf("app did not receive scoped audio and control discovery environment: %#v", vars)
	}
	args := strings.Join(tpl.Spec.Containers[2].Args, " ")
	if !strings.Contains(args, "org.bluez.GattCharacteristic1.ReadValue@/org/bluez/hci1/*") || strings.Contains(args, "--talk=org.bluez") || strings.Contains(args, "MediaTransport1") {
		t.Fatalf("unexpected D-Bus grant policy: %s", args)
	}
	cleanupManagedAttachments(tpl, true)
	if len(tpl.Spec.Volumes) != 0 || len(tpl.Spec.Containers[0].Env) != 0 || len(tpl.Spec.Containers[0].VolumeMounts) != 0 || tpl.Annotations[bluetoothaudio.GrantsKey] != "" {
		t.Fatalf("cleanup retained Bluetooth audio grant metadata or mounts: %#v", tpl)
	}
}

func TestInjectBluetoothAudioRejectsUndeclaredReuse(t *testing.T) {
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{
		{Name: "app"}, {Name: "sibling", VolumeMounts: []corev1.VolumeMount{{Name: bluetoothAudioVolumeName, MountPath: "/tmp/audio"}}},
	}}}
	grant := bluetoothaudio.Grant{
		ApplicationUID: "test-app-uid", Container: "app", Node: "node-a", Workload: "server",
		Access: []bluetoothaudio.Access{{Type: bluetoothaudio.Capture, Ref: "headset-one"}},
	}
	if err := injectBluetoothAudio(tpl, grant); err == nil {
		t.Fatal("unexpected reuse of the scoped audio volume by an undeclared container")
	}
}

func TestBluetoothAudioNodeRestrictsLegacyWorkloads(t *testing.T) {
	t.Setenv("BLUEZ_DBUS_PROXY_IMAGE", "example/bluez-proxy:test")
	ctx := context.Background()
	handler := attachmentWebhookHandler(t)
	tpl := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{
		"server": {Allow: []appcfg.WorkloadCapability{{Type: "device.bluetooth", Containers: []string{"app"}}}},
	}}
	application := &appv1alpha1.Application{Spec: appv1alpha1.ApplicationSpec{
		Attachments: []appv1alpha1.Attachment{
			{Workload: "server", Type: "device.bluetooth", Ref: "devices.bytetrade.io/bluetooth-p-1", Node: "node-a"},
		},
	}}
	if err := handler.injectAttachments(ctx, tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if !bluetoothaudio.HasUnscopedBlueZProxy(&tpl.Spec) {
		t.Fatal("opting out should preserve legacy Bluetooth behavior")
	}
	if err := handler.validateLegacyBluetoothPod(ctx, &tpl.Spec); err != nil {
		t.Fatalf("legacy pod was rejected before node opt-in: %v", err)
	}
	var node corev1.Node
	if err := handler.ctrlClient.Get(ctx, types.NamespacedName{Name: "node-a"}, &node); err != nil {
		t.Fatal(err)
	}
	node.Labels = map[string]string{bluetoothaudio.EnabledNodeLabel: bluetoothaudio.EnabledNodeValue}
	if err := handler.ctrlClient.Update(ctx, &node); err != nil {
		t.Fatal(err)
	}
	if err := handler.validateLegacyBluetoothPod(ctx, &tpl.Spec); err == nil {
		t.Fatal("pod recreation from a legacy template was accepted after node opt-in")
	}
	cleanupManagedAttachments(tpl, true)
	if err := handler.injectAttachments(ctx, tpl, "server", cfg, application); err != nil {
		t.Fatal(err)
	}
	if bluetoothaudio.HasUnscopedBlueZProxy(&tpl.Spec) {
		t.Fatal("legacy Workload received unscoped BlueZ access after node opt-in")
	}
	args := strings.Join(tpl.Spec.Containers[1].Args, " ")
	if !strings.Contains(args, "org.bluez.Device1.Connect@/org/bluez/hci1/*") || strings.Contains(args, "MediaTransport1") {
		t.Fatalf("updated Workload did not receive GATT-only BlueZ policy: %s", args)
	}
	if err := handler.validateLegacyBluetoothPod(ctx, &tpl.Spec); err != nil {
		t.Fatalf("filtered pod was rejected after node opt-in: %v", err)
	}
}
