package terminus

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/beclab/Olares/cli/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
)

func firstRelease(cfg *action.Configuration, name string) (bool, error) {
	_, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return true, nil
	}
	return false, err
}

// A lost response is resolved through Helm history. Never replay an install
// over a pending revision, a different package or an unowned deployment.
func publishOnce(ctx context.Context, cfg *action.Configuration, settings *cli.EnvSettings, name, path, ns string, values map[string]any) error {
	ch, err := loader.Load(path)
	if err != nil {
		return err
	}
	data, err := json.Marshal([]any{ch.Raw, values})
	if err != nil {
		return err
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(data))
	input := make(map[string]any, len(values)+1)
	for k, v := range values {
		input[k] = v
	}
	input["trafficRelease"] = pin
	return publishRevision(cfg, name, ns, pin, func() error { return utils.InstallCharts(ctx, cfg, settings, name, path, "", ns, input) })
}
func publishRevision(cfg *action.Configuration, name, ns, pin string, publish func() error) error {
	last, err := cfg.Releases.Last(name)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		writeErr := publish()
		last, err = cfg.Releases.Last(name)
		if err != nil || last == nil {
			return fmt.Errorf("cannot confirm %s release: %w", name, errors.Join(err, writeErr))
		}
	}
	if err != nil {
		return err
	}
	if last == nil || last.Info == nil || last.Name != name || last.Namespace != ns || last.Version != 1 || last.Info.Status != release.StatusDeployed || last.Config["trafficRelease"] != pin || pin == "" {
		return fmt.Errorf("unexpected %s revision, inspect Helm history before resuming", name)
	}
	return nil
}
