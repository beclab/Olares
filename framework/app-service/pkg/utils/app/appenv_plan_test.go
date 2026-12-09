package app_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/testutil"
	"github.com/beclab/Olares/framework/app-service/pkg/utils/app"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestInstallEnvPlanValidatesWithoutWrites(t *testing.T) {
	ctx := context.Background()
	c := fake.NewClientBuilder().WithScheme(testutil.NewScheme()).Build()
	cfg := &appcfg.ApplicationConfig{
		AppName: "model", OwnerName: "owner", Namespace: "model-shared",
		Envs: []sysv1alpha1.AppEnvVar{
			{EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "VRAM", Default: "2Gi", Value: "24Gi"}},
			{EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "REFERENCE"}, ValueFrom: &sysv1alpha1.ValueFrom{EnvName: "SOURCE"}},
		},
	}
	plan, err := app.PlanAppEnv(ctx, c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Desired.Envs[0].GetEffectiveValue(); got != "24Gi" {
		t.Fatalf("preview VRAM = %s", got)
	}
	if cfg.Envs[1].ValueFrom.Status != "" {
		t.Fatal("planning changed manifest reference status")
	}
	key := client.ObjectKeyFromObject(plan.Desired)
	if err := c.Get(ctx, key, &sysv1alpha1.AppEnv{}); !apierrors.IsNotFound(err) {
		t.Fatalf("AppEnv before admission: %v", err)
	}
	if err := c.Get(ctx, client.ObjectKey{Name: cfg.Namespace}, &corev1.Namespace{}); !apierrors.IsNotFound(err) {
		t.Fatalf("namespace before admission: %v", err)
	}
	if err := plan.Apply(ctx, c); err != nil {
		t.Fatal(err)
	}

	unchanged, err := app.PlanAppEnv(ctx, c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Envs[0].Default = "3Gi"
	cfg.Envs[0].Value = ""
	next, err := app.PlanAppEnv(ctx, c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := next.Desired.Envs[0]; got.GetEffectiveValue() != "24Gi" || got.Default != "3Gi" {
		t.Fatalf("existing override or new default lost: %+v", got)
	}
	var existing sysv1alpha1.AppEnv
	if err := c.Get(ctx, key, &existing); err != nil {
		t.Fatal(err)
	}
	if existing.Envs[0].Default != "2Gi" {
		t.Fatal("planning prematurely changed persisted default")
	}
	existing.Envs[0].Value = "4Gi"
	if err := c.Update(ctx, &existing); err != nil {
		t.Fatal(err)
	}
	if err := unchanged.Apply(ctx, c); !apierrors.IsConflict(err) {
		t.Fatalf("unchanged plan missed concurrent edit: %v", err)
	}
	if err := next.Apply(ctx, c); !apierrors.IsConflict(err) {
		t.Fatalf("expected conflict after concurrent edit, got %v", err)
	}
}

func TestUpgradeEnvRestorePreservesConcurrentEdits(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(testutil.NewScheme()).Build()
	cfg := &appcfg.ApplicationConfig{AppName: "model", OwnerName: "owner", Namespace: "model", Envs: []sysv1alpha1.AppEnvVar{{EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "SIZE", Default: "1Gi"}}}}
	plan := func() *app.AppEnvPlan {
		p, err := app.PlanAppEnv(t.Context(), c, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := plan()
	if err := old.Apply(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	cfg.Envs[0].Default = "2Gi"
	for _, conflict := range []bool{false, true} {
		next := plan()
		if err := next.Apply(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		cur := next.Desired.DeepCopy()
		if conflict {
			cur.Envs[0].Value = "3Gi"
			if err := c.Update(t.Context(), cur); err != nil {
				t.Fatal(err)
			}
		}
		err := next.Restore(t.Context(), c)
		if conflict && !apierrors.IsConflict(err) || !conflict && err != nil {
			t.Fatal(err)
		}
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(cur), cur); err != nil {
			t.Fatal(err)
		}
		if !conflict && cur.Envs[0].Default != "1Gi" || conflict && cur.Envs[0].Value != "3Gi" {
			t.Fatalf("restore lost prior or concurrent value: %+v", cur.Envs[0])
		}
	}
}

func TestUpgradeEnvRestoreRevertsReferenceResolution(t *testing.T) {
	ctx := t.Context()
	cfg := &appcfg.ApplicationConfig{AppName: "model", Namespace: "model-alice", OwnerName: "alice", Envs: []sysv1alpha1.AppEnvVar{
		{EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "MEM"}, ValueFrom: &sysv1alpha1.ValueFrom{EnvName: "SIZE"}, ApplyOnChange: true},
	}}
	before := &sysv1alpha1.AppEnv{
		ObjectMeta: metav1.ObjectMeta{Name: app.FormatAppEnvName(cfg.AppName, cfg.OwnerName), Namespace: cfg.Namespace},
		AppOwner:   cfg.OwnerName, AppName: cfg.AppName, Envs: cfg.Envs,
	}
	src := &sysv1alpha1.SystemEnv{ObjectMeta: metav1.ObjectMeta{Name: "size"}, EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "SIZE", Default: "4Gi"}}
	c := testutil.NewFakeClient(before, src)
	plan, err := app.PlanAppEnv(ctx, c, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Desired.NeedApply || plan.Desired.Envs[0].Value != "4Gi" {
		t.Fatalf("wrong planned reference: %+v", plan.Desired)
	}
	if err := plan.Apply(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := plan.Restore(ctx, c); err != nil {
		t.Fatal(err)
	}
	var got sysv1alpha1.AppEnv
	if err := c.Get(ctx, client.ObjectKeyFromObject(before), &got); err != nil {
		t.Fatal(err)
	}
	if got.NeedApply || !reflect.DeepEqual(got.Envs, before.Envs) {
		t.Fatalf("rollback left reference changes: %+v", got)
	}
}
