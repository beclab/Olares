package appinstaller

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
)

func TestRenderAllocatedNodeAtScaleUp(t *testing.T) {
	const chart = `apiVersion: apps/v1
kind: %s
metadata: {name: inference, namespace: apps}
spec:
  template:
    spec: {nodeSelector: %s}
`
	const other = `apiVersion: apps/v1
kind: Deployment
metadata: {name: inference, namespace: other}
spec: {template: {spec: {nodeSelector: {rack: north}}}}
`
	renderer := workloadNodes{namespace: "apps", nodes: map[string]string{"inference": "node-b"}}
	for _, kind := range []string{"Deployment", "StatefulSet"} {
		input := fmt.Sprintf(chart, kind, "{rack: north}") + "---\n" + other
		out, err := renderer.Run(bytes.NewBufferString(input))
		require.NoError(t, err)
		require.Contains(t, out.String(), other)
		var workload struct {
			Spec struct{ Template corev1.PodTemplateSpec }
		}
		require.NoError(t, kyaml.NewYAMLOrJSONDecoder(out, 4096).Decode(&workload))
		require.Equal(t, map[string]string{"rack": "north", corev1.LabelHostname: "node-b"}, workload.Spec.Template.Spec.NodeSelector)
	}
	_, err := renderer.Run(bytes.NewBufferString(fmt.Sprintf(chart, "Deployment", "{kubernetes.io/hostname: node-a}")))
	require.ErrorContains(t, err, "requires node node-a")
	out, err := renderer.Run(bytes.NewBufferString(fmt.Sprintf(chart, "Deployment", "null")))
	require.NoError(t, err)
	require.Contains(t, out.String(), "kubernetes.io/hostname: node-b")
}
