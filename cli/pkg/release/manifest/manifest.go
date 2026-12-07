package manifest

import (
	"bufio"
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
	"github.com/beclab/Olares/cli/pkg/release"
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
	requiredImages      map[string]bool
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
	return m.GenerateForRelease("", "")
}

func (m *Manager) GenerateForRelease(version, releaseID string) error {
	if err := m.scan(version, releaseID); err != nil {
		return fmt.Errorf("failed to scan Olares repository for images and components: %v", err)
	}

	manifestPath := filepath.Join(m.distPath, "installation.manifest")
	f, err := os.CreateTemp(m.distPath, "installation.manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()

	if err := m.writeComponents(f); err != nil {
		return err
	}

	if err := m.writeImages(f); err != nil {
		return err
	}
	if err := f.Chmod(0644); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), manifestPath)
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
		if component.ID == "olaresd" && m.requiredImages != nil && (checksumAMD64 == "" || checksumARM64 == "") {
			return fmt.Errorf("missing candidate daemon checksum for %s", fileName)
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
		if checksumAMD64 == "" {
			if m.ignoreMissingImages && !m.requiredImages[image] {
				fmt.Printf("skipping image %s due to missing checksum\n", image)
				continue
			}
			return fmt.Errorf("got empty checksum for image %s", image)
		}

		checksumARM64, err := m.downloadChecksum("arm64/" + md5Name)
		if err != nil {
			return fmt.Errorf("failed to download ARM64 checksum for %s: %v", image, err)
		}
		if checksumARM64 == "" && (m.requiredImages[image] || !m.ignoreMissingImages) {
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

func (m *Manager) scan(version, releaseID string) error {
	m.extractedComponents = nil
	m.requiredImages = nil
	var images []string
	uniqueComponents := make(map[string]BinaryOutput)
	script, err := release.DirectAuthScript(m.olaresRepoRoot)
	if err != nil {
		return err
	}
	err = filepath.Walk(m.olaresRepoRoot, func(filePath string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}

		if info.IsDir() {
			if filePath != m.olaresRepoRoot && strings.HasPrefix(info.Name(), ".") && info.Name() != ".olares" {
				return filepath.SkipDir
			}
			return nil
		}
		if script != "" && !strings.Contains(filepath.ToSlash(filePath), "/.olares/") {
			return nil
		}
		// The retired chart is removed from the direct Auth bundle. Exclude its
		// images only when building a source checkout with that install contract.
		if script != "" && strings.Contains(filepath.ToSlash(filePath), "/config/user/helm-charts/systemserver/") {
			return nil
		}

		// shortcut to Olares manifest file
		if strings.EqualFold(info.Name(), "olares.yaml") {
			content, err := os.ReadFile(filePath)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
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

		// extract image from ordinary kubernetes yaml files
		if strings.HasSuffix(filePath, ".yaml") || strings.HasSuffix(filePath, ".yml") {
			targetFile, err := os.Open(filePath)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			defer targetFile.Close()
			scanner := bufio.NewScanner(targetFile)
			scanner.Buffer(nil, 16<<20)
			for scanner.Scan() {
				line := scanner.Text()
				if !strings.HasPrefix(strings.TrimSpace(line), "image:") {
					continue
				}
				image := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "image:"))
				image = strings.Trim(image, "'")
				image = strings.Trim(image, "\"")
				// filter out dummy placeholder image names
				if strings.EqualFold(strings.TrimSpace(image), "nonexisting") {
					continue
				}
				images = append(images, image)
			}
			if err := scanner.Err(); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return err
	}
	uniqueImages := make(map[string]struct{})

	for _, image := range images {
		image = strings.TrimSpace(image)
		if image == "" {
			continue
		}

		image, err = m.patchImage(image)
		if err != nil {
			return fmt.Errorf("failed to patch image %s: %v", image, err)
		}

		if _, err := dockerref.ParseDockerRef(image); err != nil {
			continue
		}

		uniqueImages[image] = struct{}{}
	}

	var sortedImages []string
	for image := range uniqueImages {
		sortedImages = append(sortedImages, image)
	}
	sort.Strings(sortedImages)
	m.extractedImages = sortedImages
	if script != "" {
		m.extractedImages, err = directAuthManifest(script, sortedImages)
		if err != nil {
			return err
		}
		// With no input images, the release script emits only the mandatory pins.
		required, err := directAuthManifest(script, nil)
		if err != nil {
			return err
		}
		m.requiredImages = make(map[string]bool, len(required))
		for _, image := range required {
			m.requiredImages[image] = true
		}
	}

	if script != "" {
		if _, ok := uniqueComponents["olaresd"]; !ok {
			return fmt.Errorf("direct Auth bundle is missing the olaresd component")
		}
		if version == "" || releaseID == "" {
			return fmt.Errorf("direct Auth releases require the candidate daemon version and source revision")
		}
	}
	for _, component := range uniqueComponents {
		component, err = m.patchComponent(component, version, releaseID)
		if err != nil {
			return err
		}
		m.extractedComponents = append(m.extractedComponents, component)
	}

	return nil
}

// Use the same images.mf interface as the shell installer.
func directAuthManifest(script string, images []string) ([]string, error) {
	dir, err := os.MkdirTemp("", "olares-image-manifest-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "images.mf")
	if err := os.WriteFile(path, []byte(strings.Join(images, "\n")), 0600); err != nil {
		return nil, err
	}
	if err := release.RunDirectAuth(script, "manifest", path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	return strings.Fields(string(data)), err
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

func (m *Manager) patchComponent(component BinaryOutput, version, releaseID string) (BinaryOutput, error) {
	if component.ID != "olaresd" {
		return component, nil
	}

	if releaseID == "" {
		var err error
		version, releaseID, err = m.getLatestDailyBuildTagAndCommit()
		if err != nil {
			return BinaryOutput{}, fmt.Errorf("resolve legacy daily daemon version: %w", err)
		}
	}
	replace := strings.NewReplacer("#__VERSION__", version, "#__RELEASE_ID_SUFFIX__", "."+releaseID)
	component.Name = replace.Replace(component.Name)
	component.AMD64 = replace.Replace(component.AMD64)
	component.ARM64 = replace.Replace(component.ARM64)
	return component, nil

}
