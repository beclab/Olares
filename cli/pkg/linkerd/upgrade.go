package linkerd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Session binds the later framework upgrade to the verified control plane.
type Session struct {
	client   client.Client
	mesh     *action.Configuration
	system   *action.Configuration
	revision int
	pins     *checkpoint
	target   resources
}

// Upgrade publishes the target chart directly. It never bootstraps a CA
// or runs certificate hooks, even on the first standalone release.
func Upgrade(ctx context.Context, c client.Client, mesh, system *action.Configuration, dir string) (*Session, error) {
	ch, err := loader.Load(filepath.Join(dir, Name))
	if err != nil {
		return nil, err
	}
	target, err := render(ch)
	if err != nil {
		return nil, fmt.Errorf("validate Linkerd package: %w", err)
	}
	fw, err := loader.Load(filepath.Join(dir, framework))
	if err != nil {
		return nil, err
	}
	// An installer overlay can retain files removed in the new version.
	for _, file := range fw.Templates {
		if strings.HasPrefix(filepath.Base(file.Name), "linkerd-") {
			return nil, fmt.Errorf("stale Linkerd template in framework: %s", file.Name)
		}
	}
	s := &Session{client: c, mesh: mesh, system: system, target: target}
	if err := exclusive(ctx, c, func(ctx context.Context) error { return s.upgrade(ctx, ch) }); err != nil {
		return nil, err
	}
	return s, nil
}

// On a failed upgrade Helm still diffs against the last deployed manifest.
func current(store *storage.Storage, name, namespace string) (*release.Release, error) {
	r, err := store.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.Info == nil || r.Namespace != namespace || r.Name != name || r.Version < 1 {
		return nil, fmt.Errorf("invalid release %s", name)
	}
	if r.Info.Status == release.StatusFailed {
		deployed, err := store.Deployed(name)
		if err == nil {
			if deployed.Namespace != namespace || deployed.Name != name || deployed.Version >= r.Version ||
				deployed.Info == nil || deployed.Info.Status != release.StatusDeployed {
				return nil, fmt.Errorf("invalid previous release %s", name)
			}
			return deployed, nil
		}
		if !errors.Is(err, driver.ErrNoDeployedReleases) {
			return nil, err
		}
		// Helm supersedes the original just before storing the successful
		// revision. A lost final write can leave no deployed revision at all.
		// Only use that original for preflight of an interrupted CLI operation.
		if r.Version > 1 {
			history, err := store.History(name)
			if err != nil {
				return nil, err
			}
			var base *release.Release
			var lost int
			for _, rev := range history {
				if rev.Info == nil || rev.Name != name || rev.Namespace != namespace {
					return nil, fmt.Errorf("invalid %s history", name)
				}
				if rev.Info.Status == release.StatusFailed && rev.Info.Description == interrupted {
					lost = max(lost, rev.Version)
				}
				if rev.Info.Status == release.StatusSuperseded && (base == nil || base.Version < rev.Version) {
					base = rev
				}
			}
			if base != nil && base.Version < lost {
				return base, nil
			}
		}
	} else if r.Info.Status != release.StatusDeployed {
		return nil, fmt.Errorf("release %s is %s", name, r.Info.Status)
	}
	return r, nil
}

func (s *Session) legacy() (*release.Release, resources, error) {
	r, err := current(s.system.Releases, framework, framework)
	if err != nil || r == nil {
		return r, nil, err
	}
	if r.Chart == nil || r.Chart.Metadata == nil || r.Chart.Name() != "system" {
		return nil, nil, fmt.Errorf("unexpected framework release")
	}
	old, err := collect(r.Manifest, true)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range r.Hooks {
		if strings.HasPrefix(filepath.Base(h.Path), "linkerd-") && len(old) == 0 {
			return nil, nil, fmt.Errorf("orphan Linkerd hooks in os-framework")
		}
	}
	return r, old, nil
}

func (s *Session) standalone(retry bool) (*release.Release, error) {
	// A previous deployed revision is a valid patch base after a failure,
	// but it cannot authorize a framework cutover after a newer attempt.
	var r *release.Release
	var err error
	if retry {
		r, err = current(s.mesh.Releases, Name, Namespace)
	} else {
		r, err = s.mesh.Releases.Last(Name)
	}
	if err != nil || r == nil {
		return r, err
	}
	if r.Info == nil || r.Name != Name || r.Namespace != Namespace || r.Chart == nil || r.Chart.Metadata == nil || r.Chart.Name() != Name {
		return nil, fmt.Errorf("foreign Linkerd release")
	}
	published, err := collect(r.Manifest, false)
	if err != nil {
		return nil, err
	}
	if !retry && !reflect.DeepEqual(published, s.target) {
		return nil, fmt.Errorf("unexpected deployed Linkerd manifest")
	}
	return r, nil
}

func (s *Session) upgrade(ctx context.Context, ch *chart.Chart) error {
	cfg, err := tracked(ctx, s.mesh, Name, Namespace, Name)
	if err != nil {
		return err
	}
	if _, err := tracked(ctx, s.system, framework, framework, "system"); err != nil {
		return err
	}
	fw, old, err := s.legacy()
	if err != nil {
		return err
	}
	if fw == nil || fw.Info.Status == release.StatusFailed {
		return fmt.Errorf("no deployed framework to upgrade")
	}
	mesh, err := s.standalone(true)
	if err != nil {
		return err
	}
	cp, cm, err := loadCheckpoint(ctx, s.client)
	if err != nil {
		return err
	}
	id, err := targetID(ch.Metadata.Version, ch.AppVersion(), s.target)
	if err != nil {
		return err
	}
	if cp != nil && cp.Target != id {
		return fmt.Errorf("Linkerd transfer target changed")
	}
	if err := checkServices(ctx, s.client, s.target); err != nil {
		return err
	}
	var baseline kube.ResourceList
	if len(old) > 0 {
		for k, prev := range old {
			if prev.GetKind() == "Service" && !reflect.DeepEqual(prev.Object["spec"], s.target[k].Object["spec"]) {
				return fmt.Errorf("cannot change service spec during Linkerd transfer: %s", k)
			}
		}
		// On a failed first install Helm only has the target manifest.
		// Resume from the framework baseline until the first success.
		if mesh == nil || mesh.Info.Status != release.StatusDeployed {
			baseline, err = patchBase(s.mesh.KubeClient, old)
			if err != nil {
				return err
			}
			if len(baseline) != len(managed) {
				return fmt.Errorf("incomplete Linkerd migration baseline")
			}
		}
		if cp == nil {
			if mesh != nil {
				return fmt.Errorf("overlapping Linkerd releases without transfer checkpoint")
			}
			cp, err = snapshot(ctx, s.client, fw.Version)
			if err != nil {
				return err
			}
			if err := await(ctx, s.client, nil, order...); err != nil {
				return err
			}
			cp.Target = id
			if err := cp.persist(ctx, s.client); err != nil {
				return err
			}
		}
		if cp.Source != fw.Version {
			return fmt.Errorf("source framework revision changed")
		}
		if err := cp.transfer(ctx, s.client); err != nil {
			return err
		}
	} else if cp != nil {
		// A crash after Helm committed the framework but before cleanup.
		latest, err := s.system.Releases.Last(framework)
		if err != nil {
			return err
		}
		mesh, err = s.standalone(false)
		if err != nil {
			return err
		}
		if mesh == nil || latest.Version != fw.Version || fw.Version <= cp.Source || mesh.Info.Status != release.StatusDeployed {
			return fmt.Errorf("cannot verify detached Linkerd release")
		}
		if err := cp.finish(ctx, s.client, cm); err != nil {
			return err
		}
		cp = nil
	}
	if len(old) == 0 && (mesh == nil || mesh.Info.Status == release.StatusFailed) {
		return fmt.Errorf("no existing Linkerd release to upgrade")
	}
	if cp == nil {
		cp, err = snapshot(ctx, s.client, 0)
		if err != nil {
			return err
		}
	}
	return s.deploy(ctx, cfg, ch, cp, mesh, baseline)
}

// deploy applies only the target manifests, preserving the existing trust root.
func (s *Session) deploy(ctx context.Context, cfg *action.Configuration, ch *chart.Chart, cp *checkpoint, mesh *release.Release, baseline kube.ResourceList) error {
	if err := cp.verify(ctx, s.client, cp.Source > 0); err != nil {
		return err
	}
	next := 1
	if mesh != nil {
		last, err := cfg.Releases.Last(Name)
		if err != nil {
			return err
		}
		next = last.Version + 1
	}
	cfg.KubeClient = rolling{Interface: cfg.KubeClient, ctx: ctx, client: s.client, pins: cp, baseline: baseline, desired: s.target}
	if mesh == nil {
		i := action.NewInstall(cfg)
		i.Namespace = Namespace
		i.ReleaseName = Name
		i.Timeout = 5 * time.Minute
		i.DisableHooks = true
		if _, err := i.RunWithContext(ctx, ch, nil); err != nil {
			return err
		}
	} else {
		u := action.NewUpgrade(cfg)
		u.Namespace = Namespace
		u.Timeout = 5 * time.Minute
		u.MaxHistory = 10
		u.DisableHooks = true
		if _, err := u.RunWithContext(ctx, Name, ch, nil); err != nil {
			return err
		}
	}
	if err := await(ctx, s.client, s.target, order...); err != nil {
		return err
	}
	if err := cp.verify(ctx, s.client, cp.Source > 0); err != nil {
		return err
	}
	installed, err := s.standalone(false)
	if err != nil {
		return err
	}
	if installed == nil || installed.Version != next || installed.Info.Status != release.StatusDeployed || installed.Chart.Metadata.Version != ch.Metadata.Version || installed.Chart.AppVersion() != ch.AppVersion() {
		return fmt.Errorf("Linkerd was not deployed")
	}
	s.pins = cp
	s.revision = installed.Version
	return nil
}

// Keep live resources protected until Helm has actually persisted a deployed
// framework revision without them, not just until it returns from Update.
func (s *Session) WithFramework(ctx context.Context, run func(context.Context, *action.Configuration) error) error {
	if s == nil || s.pins == nil {
		return fmt.Errorf("missing Linkerd readiness receipt")
	}
	return exclusive(ctx, s.client, func(ctx context.Context) error {
		if err := s.checkRevision(); err != nil {
			return err
		}
		cfg, err := tracked(ctx, s.system, framework, framework, "system")
		if err != nil {
			return err
		}
		fw, old, err := s.legacy()
		if err != nil {
			return err
		}
		cp, cm, err := loadCheckpoint(ctx, s.client)
		if err != nil {
			return err
		}
		if fw == nil || fw.Info.Status == release.StatusFailed {
			return fmt.Errorf("no verified framework to upgrade")
		}
		if cp != nil && !reflect.DeepEqual(cp, s.pins) || len(old) > 0 && (cp == nil || cp.Source != fw.Version) {
			return fmt.Errorf("missing Linkerd transfer protection")
		}
		if err := s.pins.verify(ctx, s.client, len(old) > 0); err != nil {
			return err
		}
		if err := await(ctx, s.client, s.target, order...); err != nil {
			return err
		}
		if err := syncBundles(ctx, s.client); err != nil {
			return err
		}
		before, err := s.system.Releases.Last(framework)
		if err != nil {
			return err
		}
		if err := run(ctx, cfg); err != nil {
			return err
		}
		if err := s.checkRevision(); err != nil {
			return err
		}
		fw, old, err = s.legacy()
		if err != nil {
			return err
		}
		latest, err := s.system.Releases.Last(framework)
		if err != nil {
			return err
		}
		if fw == nil || fw.Version != before.Version+1 || fw.Version != latest.Version || fw.Info.Status != release.StatusDeployed || len(old) != 0 {
			return fmt.Errorf("framework has not released Linkerd")
		}
		if err := await(ctx, s.client, s.target, order...); err != nil {
			return err
		}
		if err := s.pins.verify(ctx, s.client, false); err != nil {
			return err
		}
		if cp != nil {
			if fw.Version <= cp.Source {
				return fmt.Errorf("stale framework deployment")
			}
			if err := cp.finish(ctx, s.client, cm); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Session) checkRevision() error {
	mesh, err := s.standalone(false)
	if err != nil {
		return err
	}
	if mesh == nil || mesh.Version != s.revision || mesh.Info.Status != release.StatusDeployed {
		return fmt.Errorf("Linkerd rollout superseded")
	}
	return nil
}
