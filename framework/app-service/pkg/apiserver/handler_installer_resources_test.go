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

func TestPrepareResourceConfigUsesPlannedAppEnv(t *testing.T) {
	cfg := &appcfg.ApplicationConfig{AppName: "model", OwnerName: "alice", Namespace: "model-alice", Envs: []sys.AppEnvVar{{EnvVarSpec: sys.EnvVarSpec{EnvName: "MEM", Default: "1Gi"}}}}
	env := &sys.AppEnv{ObjectMeta: metav1.ObjectMeta{Namespace: cfg.Namespace, Name: apputils.FormatAppEnvName(cfg.AppName, cfg.OwnerName)}, AppName: cfg.AppName, AppOwner: cfg.OwnerName, Envs: []sys.AppEnvVar{{EnvVarSpec: sys.EnvVarSpec{EnvName: "MEM", Value: "4Gi"}}}}
	stale := env.DeepCopy()
	stale.Envs[0].Value = "2Gi"
	h := Handler{apiReader: testutil.NewFakeClient(env), ctrlClient: testutil.NewFakeClient(stale)}
	planned, err := apputils.PlanAppEnv(t.Context(), h.apiReader, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// A later read must not replace the environment already passed to OAC.
	h.apiReader = h.ctrlClient
	plan, _, err := h.prepareResourceConfig(t.Context(), cfg, "", cfg, planned)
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

func TestLintEnvironmentUsesPlannedEffectiveValues(t *testing.T) {
	for _, existingValue := range []string{"", "false"} {
		t.Run("existing="+existingValue, func(t *testing.T) {
			cfg := &appcfg.ApplicationConfig{AppName: "wings", OwnerName: "alice", Namespace: "wings-alice", Envs: []sys.AppEnvVar{
				{EnvVarSpec: sys.EnvVarSpec{EnvName: "ENABLE_WINGS", Default: "true"}},
				{EnvVarSpec: sys.EnvVarSpec{EnvName: "OTHER", Default: "default"}},
			}}
			saved := &sys.AppEnv{ObjectMeta: metav1.ObjectMeta{Name: apputils.FormatAppEnvName(cfg.AppName, cfg.OwnerName), Namespace: cfg.Namespace}, Envs: []sys.AppEnvVar{{EnvVarSpec: sys.EnvVarSpec{EnvName: "ENABLE_WINGS", Value: existingValue}}}}
			reader := testutil.NewFakeClient(saved)
			plan, err := apputils.PlanAppEnv(t.Context(), reader, cfg)
			if err != nil {
				t.Fatal(err)
			}
			got := lintEnvironmentValues(plan)["olaresEnv"].(map[string]interface{})
			want := "true"
			if existingValue != "" {
				want = existingValue
			}
			if got["ENABLE_WINGS"] != want || got["OTHER"] != "default" {
				t.Fatalf("lint environment: %#v", got)
			}
			if cfg.Envs[0].Value != "" {
				t.Fatal("lint mutated config")
			}
		})
	}
	for _, plan := range []*apputils.AppEnvPlan{nil, {}} {
		if env := lintEnvironmentValues(plan)["olaresEnv"].(map[string]interface{}); len(env) != 0 {
			t.Fatalf("unexpected env: %v", env)
		}
	}
}
