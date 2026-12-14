package compute

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"github.com/beclab/api/manifest"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestLegacyWorkloadWithExplicitGPUResourcePreservesPlacement(t *testing.T) {
	for _, tc := range []struct {
		mode, resourceName, quantity string
		init, request, want          bool
	}{
		{utils.NvidiaCardType, constants.NvidiaGPU, "1", false, false, true},
		{utils.NvidiaCardType, constants.NvidiaGPUMem, "1024", true, true, true},
		{utils.IntelType, constants.IntelGPU, "1", false, true, true},
		{utils.IntelType, constants.IntelIGPU, "1", false, false, true},
		{utils.IntelGPUType, constants.IntelVGPU, "1", false, false, true},
		{utils.AMDGPUType, constants.AMDGPU, "1", false, false, true},
		{utils.NvidiaCardType, "memory", "128Mi", false, false, false},
		{utils.NvidiaCardType, constants.NvidiaGPU, "0", false, false, false},
	} {
		t.Run(tc.mode+"/"+tc.resourceName+"/"+tc.quantity, func(t *testing.T) {
			cfg := &appcfg.ApplicationConfig{SelectedGpuType: tc.mode, Accelerator: []appcfg.ResourceMode{{Mode: tc.mode}}}
			container := corev1.Container{Name: "worker"}
			device := corev1.ResourceList{corev1.ResourceName(tc.resourceName): resource.MustParse(tc.quantity)}
			if tc.request {
				container.Resources.Requests = device
			} else {
				container.Resources.Limits = device
			}
			spec := corev1.PodSpec{NodeSelector: map[string]string{corev1.LabelHostname: "node-a"}}
			if tc.init {
				spec.InitContainers = []corev1.Container{container}
			} else {
				spec.Containers = []corev1.Container{container}
			}
			selectors := map[string][]*corev1.NodeSelector{}
			if err := collectGPUNodeSelectors(cfg, &metav1.ObjectMeta{Name: "old-chart"}, spec, true, selectors); err != nil {
				t.Fatal(err)
			}
			if got := len(selectors[""]) == 1; got != tc.want {
				t.Fatalf("collected hard placement = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUpgradeChecksOnlyRetainedGPUAllocationNodes(t *testing.T) {
	for _, tc := range []struct {
		name, consumer, targetConsumer, allowedNode string
		wantConflict                                bool
	}{
		{"named incompatible", "player", "player", "control", true},
		{"named compatible", "player", "player", "worker", false},
		{"legacy incompatible", "", "", "control", true},
		{"legacy migration incompatible", "", "player", "control", true},
		{"replaced consumer", "removed", "player", "control", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := appcfg.ResourceMode{Mode: utils.IntelGPUType}
			cfg := &appcfg.ApplicationConfig{AppName: "player", OwnerName: "owner", SelectedGpuType: mode.Mode}
			if tc.targetConsumer != "" {
				cfg.WorkloadOptions = appcfg.WorkloadOptions{tc.targetConsumer: {Accelerator: &manifest.WorkloadAccelerator{Modes: []appcfg.ResourceMode{mode}}}}
				cfg.SelectedGpuTypes = map[string]string{tc.targetConsumer: mode.Mode}
			}
			cfg.GPUNodeSelectors = map[string][]*corev1.NodeSelector{tc.targetConsumer: {{NodeSelectorTerms: []corev1.NodeSelectorTerm{
				{MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{tc.allowedNode}}}},
			}}}}
			alloc := Allocation{AppName: cfg.AppName, Owner: cfg.OwnerName, Consumer: tc.consumer, Mode: mode.Mode, NodeName: "worker", DeviceID: "intel-0"}
			raw, err := json.Marshal([]Allocation{alloc})
			if err != nil {
				t.Fatal(err)
			}
			cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: allocationConfigMapNamespace, Name: allocationConfigMapName}, Data: map[string]string{allocationConfigMapKey: string(raw)}}
			c := fake.NewClientBuilder().WithObjects(cm, k8sNode("worker", "32Gi", nil)).Build()
			got, err := IncompatibleUpgradeBinding(t.Context(), c, cfg)
			if err != nil || (got != nil) != tc.wantConflict || (got != nil && got.DeviceID != alloc.DeviceID) {
				t.Fatalf("unexpected binding conflict: %+v, %v", got, err)
			}
		})
	}
}

func TestResumeRespectsGPUWorkloadRequiredNodeAffinity(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{AppName: "player", Namespace: "player-test"}
	meta := metav1.ObjectMeta{Name: "player", Namespace: cfg.Namespace, Annotations: map[string]string{"meta.helm.sh/release-name": cfg.AppName, constants.ApplicationGPUInjectAnnotation: "true"}}
	required := &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{
		{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "node-role.kubernetes.io/control-plane", Operator: corev1.NodeSelectorOpExists}}},
		{MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{"backup"}}}},
	}}
	tpl := corev1.PodTemplateSpec{Spec: corev1.PodSpec{Affinity: &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: required}}}}
	gpu := &appsv1.Deployment{ObjectMeta: meta, Spec: appsv1.DeploymentSpec{Template: tpl}}
	db := &appsv1.StatefulSet{ObjectMeta: *meta.DeepCopy(), Spec: appsv1.StatefulSetSpec{Template: *tpl.DeepCopy()}}
	db.Name = "db"
	delete(db.Annotations, constants.ApplicationGPUInjectAnnotation)
	db.Spec.Template.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms = nil
	foreign := db.DeepCopy()
	foreign.Name = "foreign"
	foreign.Annotations["meta.helm.sh/release-name"] = "another-chart"
	foreign.Annotations[constants.ApplicationGPUInjectAnnotation] = "true"
	c := fake.NewClientBuilder().WithObjects(gpu, db, foreign).Build()
	nodes := []Node{computeNode("worker", utils.IntelGPUType, 16*gi, SupportTypeMemorySlice), computeNode("control", utils.IntelGPUType, 16*gi, SupportTypeMemorySlice), computeNode("backup", utils.IntelGPUType, 16*gi, SupportTypeMemorySlice)}
	nodes[1].labels = map[string]string{"node-role.kubernetes.io/control-plane": ""}
	for _, named := range []bool{false, true} {
		key := ""
		if named {
			key = "player"
			cfg.WorkloadOptions = appcfg.WorkloadOptions{"player": {Accelerator: &manifest.WorkloadAccelerator{}}, "db": {}}
		}
		aff, err := readWorkloadNodeAffinity(t.Context(), c, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(aff) != 1 || len(aff[key]) != 1 {
			t.Fatalf("unexpected workload affinity, named=%v: %v", named, aff)
		}
		req := Requirement{Mode: utils.IntelGPUType, Consumer: key, requiredAffinity: aff[key]}
		options := listAvailableForLaunch(req, nodes, PressureSnapshot{})
		if len(options.Nodes) != 2 {
			t.Fatalf("expected two cards, got %+v", options)
		}
		for _, node := range nodes {
			choice := []BindingSelection{{NodeName: node.NodeName, DeviceID: node.Devices[0].ID, Memory: gi}}
			_, result := bindAllocations(cfg, req, choice, nodes, PressureSnapshot{})
			if node.NodeName == "worker" {
				if result.OK || result.Code != "node-affinity-mismatch:worker" {
					t.Fatalf("worker accepted or wrong reason: %+v", result)
				}
			} else if !result.OK {
				t.Fatalf("matching node rejected: %+v", result)
			}
		}
	}
}

func TestInstallUsesRenderedGPUWorkloadPlacement(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "templates"), 0755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"Chart.yaml": "apiVersion: v2\nname: player\nversion: 1.0.0\n",
		"templates/workload.yaml": `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: {{ .Release.Name }}
  namespace: {{ .Release.Namespace }}
  annotations:
    applications.app.bytetrade.io/gpu-inject: "true"
spec:
  template:
    spec:
      nodeSelector:
        kubernetes.io/hostname: intel-control
      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
            - matchExpressions:
              - key: node-role.kubernetes.io/control-plane
                operator: Exists
`,
	}
	for f, content := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := appcfg.ApplicationConfig{AppName: "player-clone", Namespace: "player-test", SelectedGpuType: utils.IntelGPUType}
	resources, err := utils.RenderReleaseResources(t.Context(), dir, cfg.AppName, cfg.Namespace, nil)
	if err != nil {
		t.Fatal(err)
	}
	card := computeNode("intel-control", utils.IntelGPUType, 8*gi, SupportTypeMemorySlice)
	card.labels = map[string]string{corev1.LabelHostname: card.NodeName, "node-role.kubernetes.io/control-plane": ""}
	worker := computeNode("intel-worker", utils.IntelGPUType, 8*gi, SupportTypeMemorySlice)
	worker.labels = map[string]string{corev1.LabelHostname: worker.NodeName}
	for _, named := range []bool{false, true} {
		if named {
			cfg.WorkloadOptions = appcfg.WorkloadOptions{cfg.AppName: {Accelerator: &manifest.WorkloadAccelerator{Modes: []appcfg.ResourceMode{{Mode: utils.IntelGPUType}}}}}
		}
		cfg.GPUNodeSelectors, err = RenderedGPUNodeSelectors(&cfg, resources)
		if err != nil {
			t.Fatal(err)
		}
		// The durable request is decoded by a different process for allocation.
		b, err := json.Marshal(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		var saved appcfg.ApplicationConfig
		if err := json.Unmarshal(b, &saved); err != nil {
			t.Fatal(err)
		}
		req, ok := SelectedRequirement(&saved)
		if named {
			reqs, err := ConsumerRequirements(&saved)
			if err != nil || len(reqs) != 1 {
				t.Fatalf("consumer requirements %v, %v", reqs, err)
			}
			req, ok = reqs[0], true
		}
		if !ok || len(req.requiredAffinity) != 2 {
			t.Fatalf("missing chart restrictions, named=%v: %+v", named, req)
		}
		if got := EvaluateInstallMode(req, []Node{worker}); got.Status != StatusNoMatchingNode {
			t.Fatalf("worker accepted: %+v", got)
		}
		if got := EvaluateInstallMode(req, []Node{worker, card}); got.Status != StatusInstallable {
			t.Fatalf("control plane rejected: %+v", got)
		}
		unlabelled := card
		unlabelled.labels = map[string]string{corev1.LabelHostname: card.NodeName}
		if req.requiredAffinity.matches(unlabelled) {
			t.Fatal("hostname alone should not satisfy required affinity")
		}
		if _, ok := PickAllocations(&saved, req, []Node{worker}, PressureSnapshot{}); ok {
			t.Fatal("allocation picked an ineligible card")
		}
	}
}

func TestGPUNodeNameRequiresActualNodeIdentity(t *testing.T) {
	mode := appcfg.ResourceMode{Mode: utils.IntelType}
	cfg := &appcfg.ApplicationConfig{WorkloadOptions: appcfg.WorkloadOptions{"gpu": {Accelerator: &manifest.WorkloadAccelerator{Modes: []appcfg.ResourceMode{mode}}}}}
	for _, rendered := range []bool{true, false} {
		specs := map[string][]*corev1.NodeSelector{}
		pod := corev1.PodSpec{NodeName: "bfl-node", NodeSelector: map[string]string{"zone": "west"}}
		if err := collectGPUNodeSelectors(cfg, &metav1.ObjectMeta{Name: "gpu"}, pod, rendered, specs); err != nil {
			t.Fatal(err)
		}
		rules := compileNodeSelectors(specs["gpu"])
		for _, tc := range []struct {
			name, zone string
			want       bool
		}{{"bfl-node", "west", true}, {"other", "west", false}, {"bfl-node", "east", false}} {
			got := rules.matches(Node{NodeName: tc.name, labels: map[string]string{"zone": tc.zone, corev1.LabelHostname: "bfl-node"}})
			if got != tc.want {
				t.Fatalf("rendered=%v node=%s zone=%s: got %v", rendered, tc.name, tc.zone, got)
			}
		}
	}
}
