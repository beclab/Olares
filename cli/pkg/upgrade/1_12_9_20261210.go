package upgrade

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Masterminds/semver/v3"
	bootstrapos "github.com/beclab/Olares/cli/pkg/bootstrap/os"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/core/connector"
	"github.com/beclab/Olares/cli/pkg/core/task"
	"github.com/beclab/Olares/cli/pkg/kubesphere/plugins"
	"github.com/beclab/Olares/cli/pkg/phase"
	"github.com/beclab/Olares/cli/pkg/terminus"
	"github.com/beclab/Olares/cli/pkg/utils"
	"gopkg.in/yaml.v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	yamlstream "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
)

type upgrader_1_12_9_20261210 struct{ breakingUpgraderBase }

func (upgrader_1_12_9_20261210) Version() *semver.Version {
	return semver.MustParse("1.12.9-20261210")
}

func kubeletMemoryClusterTasks() []task.Interface {
	if phase.GetKubeType() == common.K3s {
		return nil
	}
	// Join and upgrade both download the cluster-wide KubeletConfiguration.
	return []task.Interface{
		&task.LocalTask{Name: "UpdateKubeletMemoryPolicy", Action: new(updateKubeletMemoryPolicy)},
		&task.LocalTask{Name: "SyncLocalKubeadmMemoryPolicy", Action: new(syncLocalKubeadmMemoryPolicy)},
	}
}

type updateKubeletMemoryPolicy struct{ common.KubeAction }

func (*updateKubeletMemoryPolicy) Execute(_ connector.Runtime) error {
	config, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	ctx := context.Background()
	maps := client.CoreV1().ConfigMaps(metav1.NamespaceSystem)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cm, err := maps.Get(ctx, "kubelet-config", metav1.GetOptions{})
		if err != nil {
			return err
		}
		current := cm.Data["kubelet"]
		updated, err := withKubeletMemoryPolicy(current)
		if err != nil {
			return fmt.Errorf("read kube-system/kubelet-config: %w", err)
		}
		if updated == current {
			return nil
		}
		cm.Data["kubelet"] = updated
		_, err = maps.Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

func withKubeletMemoryPolicy(current string) (string, error) {
	var config map[string]interface{}
	if err := yaml.Unmarshal([]byte(current), &config); err != nil {
		return "", err
	}
	if config["kind"] != "KubeletConfiguration" {
		return "", fmt.Errorf("expected KubeletConfiguration, got %v", config["kind"])
	}
	original, err := yaml.Marshal(config)
	if err != nil {
		return "", err
	}
	for _, entry := range []struct{ section, key, value string }{
		{"kubeReserved", "memory", utils.NodeKubeReservedMemory},
		{"systemReserved", "memory", utils.NodeSystemReservedMemory},
		{"evictionHard", "memory.available", utils.NodeHardEvictionMemory},
		{"evictionMinimumReclaim", "memory.available", utils.NodeMinimumReclaimMemory},
	} {
		if config[entry.section] == nil {
			config[entry.section] = map[string]interface{}{}
		}
		if err := unstructured.SetNestedField(config, entry.value, entry.section, entry.key); err != nil {
			return "", err
		}
	}
	for _, section := range []string{"evictionSoft", "evictionSoftGracePeriod"} {
		unstructured.RemoveNestedField(config, section, "memory.available")
		unstructured.RemoveNestedField(config, section, "allocatableMemory.available")
		if values, ok := config[section].(map[string]interface{}); ok && len(values) == 0 {
			delete(config, section)
		}
	}
	config["evictionPressureTransitionPeriod"] = utils.NodePressureTransitionPeriod
	updated, err := yaml.Marshal(config)
	if err == nil && bytes.Equal(updated, original) {
		return current, nil
	}
	return string(updated), err
}

// The control node retains a multi-document kubeadm file for future maintenance.
type syncLocalKubeadmMemoryPolicy struct{ common.KubeAction }

func (*syncLocalKubeadmMemoryPolicy) Execute(_ connector.Runtime) error {
	path, err := filepath.EvalSymlinks("/etc/kubernetes/kubeadm-config.yaml")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncKubeadmMemoryFile(path)
}

func syncKubeadmMemoryFile(path string) error {
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// kubeadm stores several documents together. Copy the other documents unchanged.
	reader := yamlstream.NewYAMLReader(bufio.NewReader(bytes.NewReader(current)))
	var documents [][]byte
	found, changed := false, false
	for {
		data, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		var header struct{ Kind string }
		if err := yaml.Unmarshal(data, &header); err != nil {
			return err
		}
		if header.Kind == "KubeletConfiguration" {
			if found {
				return errors.New("multiple KubeletConfiguration documents in kubeadm config")
			}
			found = true
			policy, err := withKubeletMemoryPolicy(string(data))
			if err != nil {
				return err
			}
			changed = policy != string(data)
			data = []byte(policy)
		}
		documents = append(documents, data)
	}
	if !changed {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".kubeadm-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := preserveKubeadmFileOwner(file, info); err != nil {
		return err
	}
	if err := file.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if _, err := file.Write(bytes.Join(documents, []byte("---\n"))); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

type downloadKubeletConfig struct{ common.KubeAction }

func (*downloadKubeletConfig) Execute(runtime connector.Runtime) error {
	_, err := runtime.GetRunner().SudoCmd("/usr/local/bin/kubeadm upgrade node phase kubelet-config", false, true)
	return err
}

func memoryPolicyNodeTasks() []task.Interface {
	tasks := []task.Interface{&task.LocalTask{Name: "ConfigureMemoryReclaim", Action: new(bootstrapos.ConfigureMemoryReclaim)}}
	if phase.GetKubeType() == common.K3s {
		return append(tasks, regenerateKubeFilesOnNode()...)
	}
	return append(tasks,
		&task.LocalTask{Name: "DownloadKubeletConfig", Action: new(downloadKubeletConfig)},
		&task.LocalTask{Name: "RestartKubelet", Action: &terminus.SystemctlCommand{Command: "restart", UnitNames: []string{"kubelet.service"}}},
		apiServerBackUp(),
	)
}

func (u upgrader_1_12_9_20261210) UpgradeSystemComponents() []task.Interface {
	tasks := []task.Interface{&task.LocalTask{Name: "CopyEmbeddedKSManifests", Action: new(plugins.CopyEmbedFiles)}}
	tasks = append(tasks, upgradeKubernetesPrometheusRule()...)
	tasks = append(tasks, kubeletMemoryClusterTasks()...)
	return append(tasks, u.upgraderBase.UpgradeSystemComponents()...)
}

func (u upgrader_1_12_9_20261210) PostUpgradeNode() []task.Interface {
	return append(memoryPolicyNodeTasks(), u.upgraderBase.PostUpgradeNode()...)
}

func init() {
	registerDailyUpgrader(upgrader_1_12_9_20261210{})
}
