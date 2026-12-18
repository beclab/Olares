package linkerd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/release"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestFreshInstallAndReplay(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	must(t, k.install(ctx))
	before, err := trust(ctx, k.c)
	must(t, err)
	must(t, k.install(ctx))
	after, err := trust(ctx, k.c)
	must(t, err)
	r, err := k.mesh.Releases.Last(Name)
	must(t, err)
	if before != after || k.jobs != 2 || r.Version != 1 || r.Info.Status != release.StatusDeployed || len(r.Hooks) != 10 {
		t.Fatal("replayed installation changed release or certificates")
	}
	for _, name := range order {
		var d apps.Deployment
		must(t, k.c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, &d))
		roll := d.Spec.Strategy.RollingUpdate
		if d.Spec.Strategy.Type != apps.RollingUpdateDeploymentStrategyType || roll == nil || roll.MaxUnavailable == nil || roll.MaxUnavailable.IntValue() != 0 || roll.MaxSurge == nil || roll.MaxSurge.IntValue() != 1 {
			t.Fatalf("unsafe rollout strategy for %s", name)
		}
	}
}

func TestRetryBootstrapAndReinstall(t *testing.T) {
	for _, job := range []string{"linkerd-pki-init", "linkerd-webhook-certgen"} {
		t.Run(job, func(t *testing.T) {
			ctx := t.Context()
			k := setup(t)
			k.fail = job
			if err := k.install(ctx); err == nil {
				t.Fatal("failed job accepted")
			}
			k.fail = ""
			must(t, k.install(ctx))
			retained, err := trust(ctx, k.c)
			must(t, err)
			// Simulate an uninstall that retains hook-managed PKI.
			clean := setup(t)
			for key := range managed {
				o, err := readObject(ctx, k.c, key)
				must(t, err)
				must(t, k.c.Delete(ctx, o))
			}
			must(t, k.c.DeleteAllOf(ctx, &discovery.EndpointSlice{}, client.InNamespace(Namespace)))
			clean.c = k.c
			must(t, clean.install(ctx))
			after, err := trust(ctx, k.c)
			must(t, err)
			if after != retained {
				t.Fatal("reinstall changed retained credentials")
			}
		})
	}
}

func TestRefuseUnsafeBootstrap(t *testing.T) {
	for _, failure := range []string{"foreign owner", "orphaned secret", "invalid vault", "missing job", "missing control plane", "existing release"} {
		t.Run(failure, func(t *testing.T) {
			k := setup(t)
			ctx := t.Context()
			switch failure {
			case "foreign owner":
				must(t, k.c.Create(ctx, &core.Service{ObjectMeta: metav1.ObjectMeta{Name: "linkerd-identity", Namespace: Namespace, Annotations: map[string]string{releaseName: "os-framework"}}}))
			case "orphaned secret", "invalid vault":
				name := vault
				if failure == "orphaned secret" {
					name = "linkerd-identity-issuer"
				}
				must(t, k.c.Create(ctx, &core.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: Namespace}}))
			case "missing job", "missing control plane":
				f := "linkerd-pki-init.yaml"
				if failure == "missing control plane" {
					f = "linkerd-control-plane.yaml"
				}
				must(t, os.WriteFile(filepath.Join(k.dir, Name, "templates", f), nil, 0644))
			case "existing release":
				must(t, k.mesh.Releases.Create(&release.Release{Name: Name, Namespace: Namespace, Info: &release.Info{Status: release.StatusPendingInstall}, Version: 1}))
			}
			if err := k.install(ctx); err == nil || k.jobs != 0 {
				t.Fatal("unsafe initialization allowed")
			}
		})
	}
}

func TestReadinessAndLease(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	must(t, exclusive(ctx, k.c, func(ctx context.Context) error {
		if err := k.install(ctx); err == nil || !strings.Contains(err.Error(), "locked") {
			t.Fatalf("concurrent install: %v", err)
		}
		return nil
	}))
	must(t, k.install(ctx))
	must(t, k.c.Delete(ctx, &discovery.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: "linkerd-policy"}}))
	if err := endpoints(ctx, k.c); err == nil || !strings.Contains(err.Error(), "linkerd-policy") {
		t.Fatal("missing endpoint accepted")
	}
	var d apps.Deployment
	must(t, k.c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: order[0]}, &d))
	d.Spec.Template.Spec.Containers[0].Image = "unexpected"
	must(t, k.c.Update(ctx, &d))
	if err := k.install(ctx); !errors.Is(err, errTarget) {
		t.Fatalf("stale image accepted: %v", err)
	}
	if k.jobs != 2 {
		t.Fatal("replayed bootstrap jobs")
	}
}
