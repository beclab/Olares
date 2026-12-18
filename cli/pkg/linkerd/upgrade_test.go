package linkerd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestTransfer(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	k.legacy(t)
	if file := os.Getenv("OLARES_TEST_FULL_FRAMEWORK"); file != "" {
		raw, err := os.ReadFile(file)
		must(t, err)
		inventory, err := collect(string(raw), true)
		must(t, err)
		if len(inventory) != 33 {
			t.Fatal("incomplete historical inventory")
		}
	}
	before, err := snapshot(ctx, k.c, 1)
	must(t, err)
	s, err := k.upgrade(ctx)
	must(t, err)
	if s.revision != 1 || !slices.Equal(k.stages, order) || k.jobs != 2 {
		t.Fatalf("direct adoption: revision=%d stages=%v jobs=%d", s.revision, k.stages, k.jobs)
	}
	if k.patches == 0 {
		t.Fatal("no patch applied for the new control plane")
	}
	for _, name := range order {
		var d apps.Deployment
		must(t, k.c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, &d))
		roll := d.Spec.Strategy.RollingUpdate
		if d.Spec.Strategy.Type != apps.RollingUpdateDeploymentStrategyType || roll == nil ||
			roll.MaxUnavailable == nil || roll.MaxUnavailable.IntValue() != 0 ||
			roll.MaxSurge == nil || roll.MaxSurge.IntValue() != 1 {
			t.Fatalf("unsafe rollout strategy for %s", name)
		}
		if name != "linkerd-pki-guardian" && d.Spec.Template.Annotations["linkerd.io/proxy-version"] != "edge-26.9.1" {
			t.Fatalf("old control plane after upgrading %s", name)
		}
	}
	must(t, before.verify(ctx, k.c, true))
	must(t, s.WithFramework(ctx, k.detach))
	must(t, before.verify(ctx, k.c, false))
	assertPublicBundles(t, k)
	if k.deletes != 0 {
		t.Fatal("framework tried to delete Linkerd")
	}
	cp, _, err := loadCheckpoint(ctx, k.c)
	must(t, err)
	if cp != nil {
		t.Fatal("checkpoint still present")
	}
	for key, id := range before.Objects {
		o, err := before.read(ctx, k.c, key)
		must(t, err)
		if identify(o) != id {
			t.Fatalf("changed identity or keep: %s", key)
		}
	}
}

func TestFirstInstallAndUpgrade(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	if _, err := k.upgrade(ctx); err == nil || k.jobs != 0 {
		t.Fatal("upgrade initialized a missing CA")
	}
	must(t, k.install(ctx))
	ch, err := loader.Load(filepath.Join(k.dir, framework))
	must(t, err)
	i := action.NewInstall(k.framework)
	i.ReleaseName, i.Namespace = framework, framework
	_, err = i.RunWithContext(ctx, ch, nil)
	must(t, err)
	first, err := k.upgrade(ctx)
	must(t, err)
	next, err := k.upgrade(ctx)
	must(t, err)
	if first.WithFramework(ctx, k.detach) == nil {
		t.Fatal("superseded rollout reached framework")
	}
	must(t, next.WithFramework(ctx, k.detach))
	must(t, first.pins.verify(ctx, k.c, false))
	assertPublicBundles(t, k)
	if k.jobs != 2 || k.deletes != 0 {
		t.Fatal("unexpected bootstrap or prune")
	}
}

func TestResumeHandoff(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	k.legacy(t)
	cp, err := snapshot(ctx, k.c, 1)
	must(t, err)
	chart, err := loader.Load(filepath.Join(k.dir, Name))
	must(t, err)
	target, err := render(chart)
	must(t, err)
	cp.Target, err = targetID(chart.Metadata.Version, chart.AppVersion(), target)
	must(t, err)
	must(t, cp.persist(ctx, k.c))
	// Crash between two metadata patches.
	key := "Service/os-mesh/linkerd-policy"
	o, err := cp.read(ctx, k.c, key)
	must(t, err)
	must(t, patchOwner(ctx, k.c, o, false))
	k.fail = order[1]
	if _, err := k.upgrade(ctx); err == nil || !strings.Contains(err.Error(), "interrupted rollout") {
		t.Fatalf("expected interrupted rollout, got %v", err)
	}
	r, err := k.mesh.Releases.Last(Name)
	must(t, err)
	if r.Version != 1 || r.Info.Status != release.StatusFailed || r.Chart.AppVersion() != "edge-26.9.1" {
		t.Fatal("interrupted migration published an intermediate release")
	}
	if !slices.Equal(k.stages, order[:2]) {
		t.Fatalf("continued after failed deployment: %v", k.stages)
	}
	must(t, cp.verify(ctx, k.c, true))
	k.fail = ""
	k.stages = nil
	s, err := k.upgrade(ctx)
	must(t, err)
	if !slices.Equal(k.stages, order) || k.jobs != 2 {
		t.Fatal("retry did not resume the rollout safely")
	}
	fail := errors.New("framework interrupted")
	if err := s.WithFramework(ctx, func(context.Context, *action.Configuration) error { return fail }); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	must(t, cp.verify(ctx, k.c, true))
	// Then crash after the framework committed its new release.
	must(t, k.detach(ctx, k.framework))
	done, err := k.upgrade(ctx)
	must(t, err)
	must(t, cp.verify(ctx, k.c, false))
	if done.pins.Source != 0 || k.jobs != 2 || k.deletes != 0 {
		t.Fatal("retry repeated migration or hooks")
	}
	left, _, err := loadCheckpoint(ctx, k.c)
	must(t, err)
	if left != nil {
		t.Fatal("failed to finalize detached release")
	}
}

func TestRefuseUnverifiedMigration(t *testing.T) {
	for _, failure := range []string{"foreign owner", "missing CA", "issuer mismatch", "webhook mismatch", "partial inventory", "pending", "foreign chart", "tampered journal"} {
		t.Run(failure, func(t *testing.T) {
			ctx := t.Context()
			k := setup(t)
			k.legacy(t)
			r, err := k.framework.Releases.Last(framework)
			must(t, err)
			switch failure {
			case "foreign owner":
				o, err := readObject(ctx, k.c, "Service/os-mesh/linkerd-dst")
				must(t, err)
				o.SetAnnotations(map[string]string{releaseName: "someone-else"})
				must(t, k.c.Update(ctx, o))
			case "missing CA":
				must(t, k.c.Delete(ctx, &core.Secret{ObjectMeta: metav1.ObjectMeta{Name: vault, Namespace: Namespace}}))
			case "issuer mismatch", "webhook mismatch":
				name := "linkerd-identity-issuer"
				if failure == "webhook mismatch" {
					name = webhookSecrets()[0]
				}
				var secret core.Secret
				must(t, k.c.Get(ctx, client.ObjectKey{Name: name, Namespace: Namespace}, &secret))
				secret.Data = nil
				must(t, k.c.Update(ctx, &secret))
			case "partial inventory":
				r.Manifest = strings.ReplaceAll(r.Manifest, "name: linkerd-dst\n", "name: unexpected\n")
			case "pending":
				r.Info.Status = release.StatusPendingUpgrade
			case "foreign chart":
				r.Chart.Metadata.Name = "unknown"
			case "tampered journal":
				must(t, k.c.Create(ctx, &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: journal, Namespace: Namespace}}))
			}
			must(t, k.framework.Releases.Update(r))
			if _, err := k.upgrade(ctx); err == nil {
				t.Fatal("unsafe migration accepted")
			}
			o, err := readObject(ctx, k.c, "Deployment/os-mesh/linkerd-identity")
			must(t, err)
			if !owner(o, framework, framework) || o.GetAnnotations()[keep] != "" || k.jobs != 2 || k.deletes != 0 {
				t.Fatal("preflight had side effects")
			}
		})
	}
}

func TestPreserveKeepAndBlockStaleFramework(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	k.legacy(t)
	key := "Service/os-mesh/linkerd-identity"
	o, err := readObject(ctx, k.c, key)
	must(t, err)
	a := o.GetAnnotations()
	a[keep] = "keep"
	o.SetAnnotations(a)
	must(t, k.c.Update(ctx, o))
	s, err := k.upgrade(ctx)
	must(t, err)
	if err := s.WithFramework(ctx, func(context.Context, *action.Configuration) error { return nil }); err == nil {
		t.Fatal("cleaned up while old owner still deployed")
	}
	must(t, s.pins.verify(ctx, k.c, true))
	must(t, s.WithFramework(ctx, k.detach))
	o, err = s.pins.read(ctx, k.c, key)
	must(t, err)
	if !identify(o).Kept {
		t.Fatal("removed preexisting keep")
	}
}

func TestFailClosedOnStaleOrIncompletePackage(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	stale := filepath.Join(k.dir, framework, "templates", "linkerd-control-plane.yaml")
	must(t, os.WriteFile(stale, []byte("stale"), 0644))
	if _, err := k.upgrade(ctx); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("unexpected error %v", err)
	}
	must(t, os.WriteFile(filepath.Join(k.dir, framework, ".helmignore"), []byte("templates/linkerd-control-plane.yaml\n"), 0644))
	must(t, os.WriteFile(filepath.Join(k.dir, Name, "templates", "linkerd-control-plane.yaml"), nil, 0644))
	if _, err := k.upgrade(ctx); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("incomplete control plane: %v", err)
	}
	if k.jobs != 0 {
		t.Fatal("incomplete chart ran hooks")
	}
}

func TestLeaseAndReadiness(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	must(t, exclusive(ctx, k.c, func(ctx context.Context) error {
		if err := exclusive(ctx, k.c, func(context.Context) error { t.Fatal("concurrent writer admitted"); return nil }); err == nil {
			t.Fatal("lease denied without error")
		}
		return nil
	}))
	k.legacy(t)
	s, err := k.upgrade(ctx)
	must(t, err)
	must(t, k.c.Delete(ctx, &discovery.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Namespace: Namespace, Name: "linkerd-policy"}}))
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := await(short, k.c, nil, order...); err == nil || !strings.Contains(err.Error(), "linkerd-policy") {
		t.Fatalf("missing endpoint accepted: %v", err)
	}
	o, err := s.pins.read(ctx, k.c, "Service/os-mesh/linkerd-identity")
	must(t, err)
	must(t, k.c.Delete(ctx, o))
	o.SetResourceVersion("")
	must(t, k.c.Create(ctx, o))
	if err := s.pins.verify(ctx, k.c, false); err == nil {
		t.Fatal("replacement with same name accepted")
	}
}

func TestFailedConcurrentReleaseCannotAuthorizeFramework(t *testing.T) {
	ctx := t.Context()
	k := setup(t)
	k.legacy(t)
	s, err := k.upgrade(ctx)
	must(t, err)
	k.fail = order[0]
	if _, err := k.upgrade(ctx); err == nil {
		t.Fatal("expected failed deployment")
	}
	if err := s.WithFramework(ctx, func(context.Context, *action.Configuration) error { t.Fatal("crossed a failed upgrade"); return nil }); err == nil {
		t.Fatal("accepted a stale receipt")
	}
}

func TestPreflightBlocksBrokenHooksAndServiceChanges(t *testing.T) {
	for _, f := range []string{"linkerd-pki-init.yaml", "linkerd-control-plane.yaml"} {
		t.Run(f, func(t *testing.T) {
			ctx := t.Context()
			k := setup(t)
			k.legacy(t)
			p := filepath.Join(k.dir, Name, "templates", f)
			b, err := os.ReadFile(p)
			must(t, err)
			if f == "linkerd-pki-init.yaml" {
				b = nil
			} else {
				b = []byte(strings.Replace(string(b), "  clusterIP: None", "  clusterIP: 10.1.2.3", 1))
			}
			must(t, os.WriteFile(p, b, 0644))
			if _, err := k.upgrade(ctx); err == nil {
				t.Fatal("invalid chart accepted")
			}
			if _, err := snapshot(ctx, k.c, 1); err != nil {
				t.Fatal("preflight modified existing objects", err)
			}
			cp, _, err := loadCheckpoint(ctx, k.c)
			must(t, err)
			if cp != nil {
				t.Fatal("started transfer with invalid chart")
			}
		})
	}
}
