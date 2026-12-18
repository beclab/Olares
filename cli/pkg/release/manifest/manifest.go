package manifest

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
	install "github.com/beclab/Olares/cli/pkg/manifest"
	dockerref "github.com/containerd/containerd/reference/docker"
	"sigs.k8s.io/kustomize/kyaml/yaml"
)

type OlaresManifest struct {
	APIVersion string         `yaml:"apiVersion"`
	Target     string         `yaml:"target"`
	Output     OutputManifest `yaml:"output"`
}

type OutputManifest struct {
	Binaries   []BinaryOutput    `yaml:"binaries"`
	Containers []ContainerOutput `yaml:"containers"`
}

type BinaryOutput struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name"`
	AMD64 string `yaml:"amd64"`
	ARM64 string `yaml:"arm64"`
}

type ContainerOutput struct {
	Name string `yaml:"name"`
}

type Manager struct {
	olaresRepoRoot      string
	distPath            string
	cdnURL              string
	ignoreMissingImages bool
	extractedImages     []string
	meshImages          map[string]bool
	extractedComponents []BinaryOutput
}

func NewManager(olaresRepoRoot, distPath, cdnURL string, ignoreMissingImages bool) *Manager {
	return &Manager{
		olaresRepoRoot:      olaresRepoRoot,
		distPath:            distPath,
		cdnURL:              cdnURL,
		ignoreMissingImages: ignoreMissingImages,
	}
}

func (m *Manager) Generate() error {
	if err := m.scan(); err != nil {
		return fmt.Errorf("failed to scan Olares repository for images and components: %v", err)
	}

	// Do not append a partial release when a required archive is missing.
	var entries bytes.Buffer
	if err := m.writeComponents(&entries); err != nil {
		return err
	}
	if err := m.writeImages(&entries); err != nil {
		return err
	}

	manifestPath := filepath.Join(m.distPath, "installation.manifest")
	f, err := os.OpenFile(manifestPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = entries.WriteTo(f)
	return err
}

func (m *Manager) downloadChecksum(name string) (string, error) {
	resp, err := http.Get(fmt.Sprintf("%s/%s.checksum.txt", m.cdnURL, name))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	// as for now
	// the response status code of fetching a missing checksum
	// is 403 rather than 404
	// update: it seems that sometimes 404 is also returned
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
			return "", nil
		}
		return "", fmt.Errorf("failed to download checksum, status code: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read http body for checksum: %v", err)
	}

	fields := strings.Fields(string(body))
	if len(fields) == 0 {
		return "", fmt.Errorf("empty checksum response for %s", name)
	}
	return fields[0], nil
}

func (m *Manager) writeComponents(out io.Writer) error {
	for _, component := range m.extractedComponents {
		var fileName, path string
		fields := strings.Split(component.Name, ",")
		fileName = strings.TrimSpace(fields[0])
		if len(fields) > 1 {
			path = strings.TrimSpace(fields[1])
		} else {
			path = "pkg/components"
		}
		md5Name := fmt.Sprintf("%x", md5.Sum([]byte(fileName)))

		urlAMD64 := md5Name
		urlARM64 := "arm64/" + md5Name

		fmt.Printf("downloading md5 checksum for dependency %s, object: %s\n", fileName, md5Name)

		checksumAMD64, err := m.downloadChecksum(urlAMD64)
		if err != nil {
			return err
		}

		checksumARM64, err := m.downloadChecksum(urlARM64)
		if err != nil {
			return err
		}

		_, err = fmt.Fprintf(out, "%s,%s,%s,%s,%s,%s,%s,%s\n",
			fileName, path, "", urlAMD64, checksumAMD64, urlARM64, checksumARM64, component.ID)
		if err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) writeImages(out io.Writer) error {
	for _, image := range m.extractedImages {
		// Generate MD5 hash of the image name
		md5Name := fmt.Sprintf("%x", md5.Sum([]byte(image)))

		// Define URLs for both architectures
		urlAMD64 := md5Name + ".tar.gz"
		urlARM64 := "arm64/" + md5Name + ".tar.gz"

		fmt.Printf("downloading checksum for image %s, object: %s\n", image, md5Name)

		checksumAMD64, err := m.downloadChecksum(md5Name)
		if err != nil {
			return fmt.Errorf("failed to download AMD64 checksum for %s: %v", image, err)
		}
		// The controller runs before the framework and has no image fallback.
		required := m.meshImages[image] || strings.HasPrefix(strings.TrimPrefix(image, "docker.io/"), "beclab/app-service:")
		if checksumAMD64 == "" {
			if m.ignoreMissingImages && !required {
				fmt.Printf("skipping image %s due to missing checksum\n", image)
				continue
			}
			return fmt.Errorf("got empty checksum for image %s", image)
		}

		checksumARM64, err := m.downloadChecksum("arm64/" + md5Name)
		if err != nil {
			return fmt.Errorf("failed to download ARM64 checksum for %s: %v", image, err)
		}

		if required && checksumARM64 == "" {
			return fmt.Errorf("got empty ARM64 checksum for image %s", image)
		}
		_, err = fmt.Fprintf(out, "%s.tar.gz,%s,%s,%s,%s,%s,%s,%s\n",
			md5Name, "images", "images.mf", urlAMD64, checksumAMD64, urlARM64, checksumARM64, image)
		if err != nil {
			return fmt.Errorf("failed to write to manifest file: %v", err)
		}
	}

	return nil
}

func (m *Manager) scan() error {
	var images []string
	var meshTemplates int
	uniqueComponents := make(map[string]BinaryOutput)

	err := filepath.WalkDir(m.olaresRepoRoot, func(filePath string, info os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			// A checkout may contain other release branches with their own
			// images and binary IDs. Only package the selected checkout.
			if filePath != m.olaresRepoRoot && (info.Name() == ".worktrees" || info.Name() == ".git") {
				return filepath.SkipDir
			}
			return nil
		}

		isManifest := strings.EqualFold(info.Name(), "olares.yaml")
		if !isManifest && !strings.HasSuffix(filePath, ".yaml") && !strings.HasSuffix(filePath, ".yml") {
			return nil
		}
		// The wizard packages module .olares trees. Example charts, fault
		// fixtures and previously generated wizard files are not inputs.
		rel, err := filepath.Rel(m.olaresRepoRoot, filePath)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch rel {
		case "framework/app-gateway/.olares/config/cluster/deploy/entry-channel.yaml", "framework/app-service/.olares/config/cluster/deploy/traffic-controller.yaml":
			meshTemplates++
		}
		// KubeSphere bundles these charts directly into the CLI.
		if !strings.Contains(rel, "/.olares/") && !strings.HasPrefix(rel, "cli/pkg/kubesphere/plugins/files/build/") {
			return nil
		}
		content, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}
		if isManifest {
			olaresManifest := &OlaresManifest{}
			err = yaml.Unmarshal(content, olaresManifest)
			if err != nil {
				return fmt.Errorf("failed to unmarshal olares manifest %s: %v", filePath, err)
			}

			for _, c := range olaresManifest.Output.Containers {
				images = append(images, c.Name)
			}

			for _, b := range olaresManifest.Output.Binaries {
				uniqueComponents[b.ID] = b
			}

			return nil
		}

		// A long inline value must not hide the rest of a template.
		for line := range bytes.Lines(content) {
			// A container can start with either its name or its image.
			field := bytes.TrimSpace(line)
			if len(field) >= 2 && field[0] == '-' && (field[1] == ' ' || field[1] == '\t') {
				field = bytes.TrimSpace(field[1:])
			}
			value, ok := bytes.CutPrefix(field, []byte("image:"))
			if !ok {
				continue
			}
			image := strings.Trim(string(bytes.TrimSpace(value)), "'\"")
			if !strings.EqualFold(image, "nonexisting") {
				images = append(images, image)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("scan release inputs: %w", err)
	}

	uniqueImages := make(map[string]string)

	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}

		image, err = m.patchImage(image)
		if err != nil {
			return fmt.Errorf("failed to patch image %s: %v", image, err)
		}

		ref, err := dockerref.ParseDockerRef(image)
		if err != nil {
			continue
		}

		uniqueImages[image] = ref.String()
	}

	var sortedImages []string
	for image, ref := range uniqueImages {
		// CDN keys hash the literal spelling. Prefer the corresponding
		// short Docker Hub name only if the release actually declares it.
		if short, ok := strings.CutPrefix(image, "docker.io/"); ok && uniqueImages[short] == ref {
			continue
		}
		sortedImages = append(sortedImages, image)
	}
	sort.Strings(sortedImages)
	m.meshImages = nil
	if meshTemplates != 0 {
		if meshTemplates != 2 {
			return fmt.Errorf("incomplete Mesh templates")
		}
		m.meshImages = make(map[string]bool)
		for _, name := range install.MeshRepositories() {
			repo := "beclab/" + name
			var match string
			for _, image := range sortedImages {
				ref := strings.TrimPrefix(image, "docker.io/")
				if !strings.HasPrefix(ref, repo+":") && !strings.HasPrefix(ref, repo+"@") {
					continue
				}
				if match != "" {
					return fmt.Errorf("ambiguous Mesh release for %s", repo)
				}
				if ref == repo+":latest" {
					return fmt.Errorf("unversioned Mesh release for %s", repo)
				}
				match = image
			}
			if match == "" {
				return fmt.Errorf("missing Mesh release for %s", repo)
			}
			m.meshImages[match] = true
		}
	}
	var components []BinaryOutput
	for _, component := range uniqueComponents {
		component, err := m.patchComponent(component)
		if err != nil {
			return err
		}
		components = append(components, component)
	}
	sort.Slice(components, func(i, j int) bool { return components[i].ID < components[j].ID })
	m.extractedImages = sortedImages
	m.extractedComponents = components
	return nil
}

func (m *Manager) getLatestDailyBuildTagAndCommit() (string, string, error) {
	cmd := exec.Command("git", "tag", "-l")
	cmd.Dir = m.olaresRepoRoot
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("failed to get git tags: %v", err)
	}

	tags := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(tags) == 0 || (len(tags) == 1 && tags[0] == "") {
		return "", "", fmt.Errorf("no git tags found")
	}

	var dailyTags []string
	dailyBuildRegex := regexp.MustCompile(`^\d+\.\d+\.\d-\d{8}$`)

	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if dailyBuildRegex.MatchString(tag) {
			dailyTags = append(dailyTags, tag)
		}
	}

	if len(dailyTags) == 0 {
		return "", "", fmt.Errorf("no daily build tags found")
	}

	sort.Slice(dailyTags, func(i, j int) bool {
		iv, err := semver.NewVersion(dailyTags[i])
		if err != nil {
			return true
		}
		jv, err := semver.NewVersion(dailyTags[j])
		if err != nil {
			return false
		}
		return iv.LessThan(jv)
	})
	tag := dailyTags[len(dailyTags)-1]
	parseCommitCMD := exec.Command("git", "rev-parse", "--short=7", tag)
	parseCommitCMD.Dir = m.olaresRepoRoot
	commitSHA, err := parseCommitCMD.CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("failed to parse git commit: %v", err)
	}
	return tag, strings.TrimSpace(string(commitSHA)), nil
}

// Helper function to patch extracted image name
// before validating it
// for now just backup-server is patched
func (m *Manager) patchImage(image string) (string, error) {
	backupServerImageVersionTpl := "{{ $backupVersion }}"
	if !strings.Contains(image, backupServerImageVersionTpl) {
		return image, nil
	}
	backupConfigPath := filepath.Join(m.olaresRepoRoot, "framework/backup-server/.olares/config/cluster/deploy/backup_server.yaml")
	content, err := os.ReadFile(backupConfigPath)
	if err != nil {
		return "", err
	}

	// Extract backup version using regex
	re := regexp.MustCompile(`{{ \$backupVersion := "(.*)" }}`)
	matches := re.FindStringSubmatch(string(content))
	if len(matches) != 2 {
		return "", fmt.Errorf("backup version not found in config")
	}
	backupVersion := matches[1]

	// Replace version
	fmt.Printf("patching backup server version to %s\n", backupVersion)
	image = strings.ReplaceAll(image, backupServerImageVersionTpl, backupVersion)
	return image, nil
}

func (m *Manager) patchComponent(component BinaryOutput) (BinaryOutput, error) {
	if component.ID != "olaresd" {
		return component, nil
	}

	latestDailyBuildTag, latestDailyBuildCommit, err := m.getLatestDailyBuildTagAndCommit()
	if err != nil {
		return BinaryOutput{}, fmt.Errorf("failed to get latest daily build tag (required to replace olaresd version): %v", err)
	}

	fmt.Printf("patching olaresd version to %s\n", latestDailyBuildTag)

	component.Name = strings.ReplaceAll(component.Name, "#__VERSION__", latestDailyBuildTag)
	component.AMD64 = strings.ReplaceAll(component.AMD64, "#__VERSION__", latestDailyBuildTag)
	component.ARM64 = strings.ReplaceAll(component.ARM64, "#__VERSION__", latestDailyBuildTag)

	releaseIDSuffix := fmt.Sprintf(".%s", latestDailyBuildCommit)
	component.Name = strings.ReplaceAll(component.Name, "#__RELEASE_ID_SUFFIX__", releaseIDSuffix)
	component.AMD64 = strings.ReplaceAll(component.AMD64, "#__RELEASE_ID_SUFFIX__", releaseIDSuffix)
	component.ARM64 = strings.ReplaceAll(component.ARM64, "#__RELEASE_ID_SUFFIX__", releaseIDSuffix)
	return component, nil

}
