// Package meshimage handles release image references shared by packaging and installation.
package meshimage

import (
	_ "crypto/sha256"
	dockerref "github.com/containerd/containerd/reference/docker"
	"strings"
)

// Valid uses the same Docker reference parser as the 1.12.9 manifest.
// Preserve the literal reference: offline archive names depend on its spelling.
func Valid(repo, image string) bool {
	if !strings.HasPrefix(image, repo+":") && !strings.HasPrefix(image, repo+"@sha256:") {
		return false
	}
	ref, err := dockerref.ParseDockerRef(image)
	if err != nil || ref.Name() != "docker.io/"+repo {
		return false
	}
	return ref.String() == "docker.io/"+image && image != repo+":latest" && image != repo+":unpublished"
}

// Controller restores the reference from the packaged Chart's appVersion.
// Older packages store the full sha256: value in this field.
func Controller(version string) string {
	if strings.HasPrefix(version, "sha256:") {
		return "beclab/app-service@" + version
	}
	return "beclab/app-service:" + version
}
