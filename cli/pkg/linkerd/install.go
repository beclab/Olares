package linkerd

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/beclab/Olares/cli/pkg/utils"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Install is only used by the new-install pipeline. A rerun can complete
// interrupted bootstrap jobs but must never adopt another release's objects.
func Install(ctx context.Context, c client.Client, cfg *action.Configuration, dir string) error {
	ch, err := loader.Load(filepath.Join(dir, Name))
	if err != nil {
		return err
	}
	target, err := render(ch)
	if err != nil {
		return fmt.Errorf("validate Linkerd package: %w", err)
	}
	return exclusive(ctx, c, func(ctx context.Context) error {
		cfg, err := tracked(ctx, cfg, Name, Namespace, Name)
		if err != nil {
			return err
		}
		s := Session{client: c, mesh: cfg, target: target}
		r, err := s.standalone(true)
		if err != nil {
			return err
		}
		if cp, _, err := loadCheckpoint(ctx, c); err != nil {
			return err
		} else if cp != nil {
			return fmt.Errorf("Linkerd upgrade in progress")
		}
		if r == nil || r.Info.Status == release.StatusFailed {
			if err := checkBootstrap(ctx, c, r != nil); err != nil {
				return err
			}
			settings := cli.New()
			settings.SetNamespace(Namespace)
			if err := utils.UpgradeCharts(ctx, cfg, settings, Name, filepath.Join(dir, Name), "", Namespace, nil, false); err != nil {
				return err
			}
		} else {
			// A repaired installer can carry a new target. Never replay
			// bootstrap hooks or replace PKI over a deployed control plane.
			last, err := cfg.Releases.Last(Name)
			if err != nil {
				return err
			}
			published, err := collect(r.Manifest, false)
			if err != nil {
				return err
			}
			if last.Version != r.Version || r.Chart.Metadata.Version != ch.Metadata.Version || r.Chart.AppVersion() != ch.AppVersion() || !reflect.DeepEqual(published, target) {
				pins, err := snapshot(ctx, c, 0)
				if err != nil {
					return err
				}
				if err = checkServices(ctx, c, target); err != nil {
					return err
				}
				return s.deploy(ctx, cfg, ch, pins, r, nil)
			}
		}
		if err := await(ctx, c, target, order...); err != nil {
			return err
		}
		for k := range managed {
			o, err := readObject(ctx, c, k)
			if err != nil {
				return err
			}
			if !owner(o, Name, Namespace) {
				return fmt.Errorf("foreign Linkerd resource %s", k)
			}
		}
		if err := syncBundles(ctx, c); err != nil {
			return err
		}
		deployed, err := s.standalone(false)
		if err != nil {
			return err
		}
		if deployed == nil || deployed.Info.Status != release.StatusDeployed || deployed.Chart.Metadata.Version != ch.Metadata.Version || deployed.Chart.AppVersion() != ch.AppVersion() {
			return fmt.Errorf("Linkerd installation did not complete")
		}
		return nil
	})
}

// Allow a clean reinstall to reuse a complete retained PKI. A failed first
// install may also have stopped part way through its initialization jobs.
func checkBootstrap(ctx context.Context, c client.Reader, retry bool) error {
	var ca core.Secret
	err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: vault}, &ca)
	empty := apierrors.IsNotFound(err)
	if err != nil && !empty {
		return err
	}
	for k := range managed {
		o, err := readObject(ctx, c, k)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !retry || empty || !owner(o, Name, Namespace) {
			return fmt.Errorf("unexpected existing Linkerd object %s", k)
		}
	}
	if !empty {
		_, err := credentials(ctx, c, nil, retry)
		return err
	}
	for _, name := range append([]string{"linkerd-identity-issuer"}, webhookSecrets()...) {
		var secret core.Secret
		err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: name}, &secret)
		if err == nil {
			return fmt.Errorf("orphaned Linkerd certificate %s", name)
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
	}
	var roots core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "linkerd-identity-trust-roots"}, &roots); !apierrors.IsNotFound(err) {
		return fmt.Errorf("cannot confirm empty Linkerd trust store")
	}
	return nil
}

func webhookSecrets() []string {
	var names []string
	for _, hook := range webhooks {
		names = append(names, hook.service+"-k8s-tls")
	}
	return names
}
