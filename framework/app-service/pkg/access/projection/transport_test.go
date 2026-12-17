package projection

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func meshed(labels map[string]string) *metav1.LabelSelector {
	m := maps.Clone(labels)
	m[meshLabel] = "os-mesh"
	return &metav1.LabelSelector{MatchLabels: m}
}

func TestMeshIngress(t *testing.T) {
	p := meshIngress("os-framework")
	require.Equal(t, "os-framework", p.Namespace)
	raw, err := json.Marshal(p.Spec)
	require.NoError(t, err)
	require.JSONEq(t, `{"podSelector":{"matchLabels":{"linkerd.io/control-plane-ns":"os-mesh"}},"policyTypes":["Ingress"],"ingress":[{"from":[{"namespaceSelector":{},"podSelector":{"matchLabels":{"linkerd.io/control-plane-ns":"os-mesh"}}}],"ports":[{"port":4143,"protocol":"TCP"}]}]}`, string(raw))
}
