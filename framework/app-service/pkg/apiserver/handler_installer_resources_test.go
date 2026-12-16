package apiserver

import (
	"fmt"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	apputils "github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	sys "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	"github.com/beclab/api/manifest"
	"helm.sh/helm/v3/pkg/kube"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPrepareResourceConfigReadsCurrentAppEnv(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{AppName: "model", OwnerName: "alice", Namespace: "model-alice", Envs: []sys.AppEnvVar{{EnvVarSpec: sys.EnvVarSpec{EnvName: "MEM", Default: "1Gi"}}}}
	env := &sys.AppEnv{ObjectMeta: metav1.ObjectMeta{Namespace: cfg.Namespace, Name: apputils.FormatAppEnvName(cfg.AppName, cfg.OwnerName)}, AppName: cfg.AppName, AppOwner: cfg.OwnerName, Envs: []sys.AppEnvVar{{EnvVarSpec: sys.EnvVarSpec{EnvName: "MEM", Value: "4Gi"}}}}
	stale := env.DeepCopy()
	stale.Envs[0].Value = "2Gi"
	h := Handler{runningPodReader: testutil.NewFakeClient(env), ctrlClient: testutil.NewFakeClient(stale)}
	plan, _, err := h.prepareResourceConfig(t.Context(), cfg, "", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Desired.Envs[0].Value; got != "4Gi" {
		t.Fatalf("admitted value = %q", got)
	}
}

func TestRetainedUpgradeSurgeUsesEffectiveTemplate(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{Namespace: "lab", WorkloadOptions: appcfg.WorkloadOptions{"gpu": {Accelerator: &manifest.WorkloadAccelerator{Modes: []appcfg.ResourceMode{{Mode: utils.IntelType}}}}}, SelectedGpuTypes: map[string]string{"gpu": utils.IntelType}}
	retained := map[string][]compute.BindingSelection{"gpu": {{NodeName: "bfl-node"}}}
	deployment := func(value, selector, strategy string) kube.ResourceList {
		m := fmt.Sprintf(`apiVersion: apps/v1
kind: Deployment
metadata: {name: gpu, namespace: lab}
spec:
  replicas: 2
  strategy: {type: %s}
  template:
    spec:
      %s
      containers:
      - name: gpu
        image: app:1
        env: [{name: APP_ENDPOINT, value: %q}]
`, strategy, selector, value)
		rs, err := utils.ResourceListFromManifest(m)
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	const endpoint = "owner.zone:30210"
	old := deployment(endpoint, "nodeSelector: {kubernetes.io/hostname: bfl-node}", "RollingUpdate")
	for _, tc := range []struct {
		name, env, selector, strategy string
		changed                       bool
		want                          int32
	}{
		{"same release values", endpoint, "", "RollingUpdate", false, 0},
		{"same declared hostname", endpoint, "nodeSelector: {kubernetes.io/hostname: bfl-node}", "RollingUpdate", false, 0},
		{"changed exposed port", "owner.zone:30211", "", "RollingUpdate", false, 1},
		{"changed nodeName", endpoint, "nodeName: other", "RollingUpdate", false, 1},
		{"changed provisioning", endpoint, "", "RollingUpdate", true, 1},
		{"recreate", "owner.zone:30211", "", "Recreate", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := setUpgradeSurge(cfg, old, deployment(tc.env, tc.selector, tc.strategy), retained, tc.changed); err != nil {
				t.Fatal(err)
			}
			if got := cfg.GPUUpgradeSurge["gpu"]; got != tc.want {
				t.Fatalf("surge = %d; want %d", got, tc.want)
			}
		})
	}
}
