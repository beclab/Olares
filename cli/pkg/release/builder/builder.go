package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/beclab/Olares/cli/pkg/core/util"
	"github.com/beclab/Olares/cli/pkg/release"
	"github.com/beclab/Olares/cli/pkg/release/app"
	"github.com/beclab/Olares/cli/pkg/release/manifest"
)

type Builder struct {
	olaresRepoRoot  string
	vendorRepoPath  string
	distPath        string
	version         string
	manifestManager *manifest.Manager
	appManager      *app.Manager
}

func NewBuilder(olaresRepoRoot, version, cdnURL string, ignoreMissingImages bool) *Builder {
	distPath := filepath.Join(olaresRepoRoot, ".dist/install-wizard")
	vendorRepoPath := os.Getenv("OLARES_VENDOR_REPO_PATH")
	if vendorRepoPath == "" {
		vendorRepoPath = "/"
	}
	return &Builder{
		olaresRepoRoot:  olaresRepoRoot,
		vendorRepoPath:  vendorRepoPath,
		distPath:        distPath,
		version:         version,
		manifestManager: manifest.NewManager(olaresRepoRoot, distPath, cdnURL, ignoreMissingImages),
		appManager:      app.NewManager(olaresRepoRoot, distPath),
	}
}

func (b *Builder) Build() (string, error) {
	var releaseID string
	script, err := release.DirectAuthScript(b.olaresRepoRoot)
	if err != nil {
		return "", err
	}
	if script != "" {
		cmd := exec.Command("git", "rev-parse", "--short=7", "HEAD")
		cmd.Dir = b.olaresRepoRoot
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("resolve installer source revision: %w", err)
		}
		releaseID = strings.TrimSpace(string(out))
	}
	// Clean previous build
	if err := os.RemoveAll(b.distPath); err != nil {
		return "", fmt.Errorf("failed to clean previous dist directory: %v", err)
	}

	// Create dist directory if not exists
	if err := os.MkdirAll(b.distPath, 0755); err != nil {
		return "", err
	}

	// Package apps
	if err := b.appManager.Package(); err != nil {
		return "", fmt.Errorf("package apps failed: %v", err)
	}

	// Generate manifest
	if err := b.manifestManager.GenerateForRelease(b.version, releaseID); err != nil {
		return "", fmt.Errorf("failed to generate manifest: %v", err)
	}

	// archive the install-wizard
	return b.archive(releaseID)

}

func (b *Builder) archive(releaseID string) (string, error) {
	versionStr := "v" + b.version
	files := []string{
		filepath.Join(b.distPath, "wizard/config/settings/templates/terminus_cr.yaml"),
		filepath.Join(b.distPath, "install.sh"),
		filepath.Join(b.distPath, "install.ps1"),
		filepath.Join(b.distPath, "joincluster.sh"),
		filepath.Join(b.distPath, "installation.manifest"),
	}

	for _, file := range files {
		if releaseID != "" {
			if err := util.ReplaceInFile(file, "#__RELEASE_ID__", releaseID); err != nil {
				return "", err
			}
		}
		if err := util.ReplaceInFile(file, "#__VERSION__", b.version); err != nil {
			return "", err
		}
		if err := util.ReplaceInFile(file, "#__REPO_PATH__", b.vendorRepoPath); err != nil {
			return "", err
		}
	}

	tarFile := filepath.Join(b.olaresRepoRoot, fmt.Sprintf("install-wizard-%s.tar.gz", versionStr))
	return tarFile, util.Tar(b.distPath, tarFile, b.distPath)
}
