package upgrade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/release/download"
	"github.com/beclab/Olares/daemon/pkg/cli"
	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/commands"
	"k8s.io/klog/v2"
)

type downloadCLI struct {
	commands.Operation
	installedVersion func() (*semver.Version, error)
	// cdn overrides this machine's release CDN when non-empty.
	cdn string
}

var _ commands.Interface = &downloadCLI{}

func NewDownloadCLI() commands.Interface {
	return &downloadCLI{
		Operation: commands.Operation{
			Name: commands.DownloadCLI,
		},
		installedVersion: installedCLIVersion,
	}
}

// Explicit URLs identify different builds of the same version. A plain
// version-only request keeps the legacy installed-version check.
func cliSource(target state.UpgradeTarget) download.Source {
	return download.Source{
		Path: filepath.Join(commands.TERMINUS_BASE_DIR, "pkg", "components", "olares-cli-v"+target.Version.Original()),
		URL:  target.CliURL,
	}
}

func cliMatches(target state.UpgradeTarget, installed *semver.Version, path string) bool {
	return installed.Equal(&target.Version) && (target.CliURL == "" || cliSource(target).Matches(path))
}

func (i *downloadCLI) Execute(ctx context.Context, p any) (res any, err error) {
	target, ok := p.(state.UpgradeTarget)
	if !ok {
		return nil, errors.New("invalid param")
	}
	// Node preparation is reentrant, and the selected CLI may already have
	// been installed before olaresd restarted. Do not make a fresh CDN request
	// for a binary that installCLI would deliberately leave untouched.
	readVersion := i.installedVersion
	if readVersion == nil {
		readVersion = installedCLIVersion
	}
	if current, err := readVersion(); err == nil && cliMatches(target, current, cli.TERMINUS_CLI) {
		return newExecutionRes(true, nil), nil
	} else if err != nil {
		klog.Warningf("Failed to read the installed olares-cli version: %v, downloading anyway", err)
	}

	if err := stageCLI(ctx, target, i.cdn); err != nil {
		return nil, err
	}
	return newExecutionRes(true, nil), nil
}

func stageCLI(ctx context.Context, target state.UpgradeTarget, cdn string) error {
	source := cliSource(target)
	if source.Matches(source.Path) {
		return nil
	}
	destDir := filepath.Dir(source.Path)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("failed to create components directory: %v", err)
	}

	downloadURL := target.CliURL
	if downloadURL == "" {
		if cdn == "" {
			cdn = commands.OLARES_CDN_SERVICE
		}
		downloadURL = CLIDownloadURL(cdn, target.Version.Original(), releaseArch())
	}
	tarFile := source.Path + ".tar.gz"

	for attempt := 0; attempt < 3; attempt++ {
		downloadErr := download.Fetch(ctx, downloadURL, tarFile, nil)
		if downloadErr == nil {
			break
		}
		if attempt == 2 {
			return fmt.Errorf("failed to download olares-cli after 3 attempts: %w", downloadErr)
		}
		timer := time.NewTimer(time.Duration(attempt+1) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}

	if err := extractTarGz(tarFile, destDir); err != nil {
		return fmt.Errorf("failed to extract olares-cli: %v", err)
	}

	binaryPath := filepath.Join(destDir, "olares-cli")
	if err := os.Rename(binaryPath, source.Path); err != nil {
		return fmt.Errorf("failed to rename olares-cli binary: %v", err)
	}

	if err := os.Chmod(source.Path, 0755); err != nil {
		return fmt.Errorf("failed to make olares-cli executable: %v", err)
	}

	os.Remove(tarFile)
	if source.URL != "" {
		if err := source.Record(); err != nil {
			return fmt.Errorf("record CLI release: %w", err)
		}
	}

	return nil
}
