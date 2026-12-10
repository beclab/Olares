package appinstaller

import (
	"bufio"
	"bytes"
	"fmt"
	"io"

	"github.com/beclab/Olares/framework/app-service/pkg/compute"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"helm.sh/helm/v3/pkg/postrender"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// Helm's three-way merge retains a hostname written only by admission. Render
// the new allocation on scale-up so moving a paused consumer also replaces a
// hostname left on a Deployment or StatefulSet by an older app-service.
func (h *HelmOps) scaleNodeRenderer(replicas int32) (postrender.PostRenderer, error) {
	if replicas == 0 {
		return nil, nil
	}
	eligible := make(map[string]bool)
	for _, consumer := range h.app.GPUConsumers() {
		mode, ok := h.app.SelectedConsumerMode(consumer)
		if ok && mode.Mode != utils.CPUType && !compute.IsHAMIMode(mode.Mode) {
			eligible[consumer.Name] = true
		}
	}
	if len(eligible) == 0 {
		return nil, nil
	}
	c, err := client.New(h.kubeConfig, client.Options{})
	if err != nil {
		return nil, err
	}
	rows, err := compute.FindAllocationsForApp(h.ctx, c, h.app.AppName, h.app.OwnerName)
	if err != nil {
		return nil, err
	}
	nodes := make(map[string]string)
	for _, row := range rows {
		if eligible[row.Consumer] && row.NodeName != "" && nodes[row.Consumer] == "" {
			nodes[row.Consumer] = row.NodeName
		}
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	return workloadNodes{namespace: h.app.Namespace, nodes: nodes}, nil
}

type workloadNodes struct {
	namespace string
	nodes     map[string]string
}

func (w workloadNodes) Run(rendered *bytes.Buffer) (*bytes.Buffer, error) {
	reader := kyaml.NewYAMLReader(bufio.NewReader(rendered))
	var result bytes.Buffer
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			return &result, nil
		}
		if err != nil {
			return nil, err
		}
		var header metav1.PartialObjectMetadata
		if err := yaml.Unmarshal(doc, &header); err != nil {
			return nil, err
		}
		target := w.nodes[header.Name]
		if target != "" && header.APIVersion == "apps/v1" && (header.Kind == "Deployment" || header.Kind == "StatefulSet") &&
			(header.Namespace == "" || header.Namespace == w.namespace) {
			doc, err = renderWorkloadNode(doc, header.Name, target)
			if err != nil {
				return nil, err
			}
		}
		result.WriteString("---\n")
		result.Write(doc)
		result.WriteByte('\n')
	}
}

func renderWorkloadNode(doc []byte, workload, target string) ([]byte, error) {
	var obj unstructured.Unstructured
	if err := yaml.Unmarshal(doc, &obj); err != nil {
		return nil, err
	}
	path := []string{"spec", "template", "spec", "nodeSelector"}
	selector, _, err := unstructured.NestedFieldNoCopy(obj.Object, path...)
	if err != nil {
		return nil, err
	}
	if selector == nil {
		unstructured.RemoveNestedField(obj.Object, path...)
	}
	path = append(path, corev1.LabelHostname)
	host, _, err := unstructured.NestedString(obj.Object, path...)
	if err != nil {
		return nil, err
	}
	if host == target {
		return doc, nil
	}
	if host != "" {
		return nil, fmt.Errorf("workload %s requires node %s, conflicting with its compute allocation on %s", workload, host, target)
	}
	if err := unstructured.SetNestedField(obj.Object, target, path...); err != nil {
		return nil, err
	}
	return yaml.Marshal(&obj)
}
