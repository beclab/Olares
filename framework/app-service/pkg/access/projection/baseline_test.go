package projection

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBaseline(t *testing.T) {
	_, err := Baseline("")
	require.Error(t, err)
	p, err := Baseline("user-space-alice")
	require.NoError(t, err)
	raw, err := json.Marshal(p.Spec)
	require.NoError(t, err)
	require.JSONEq(t, `{"podSelector":{"matchExpressions":[{"key":"linkerd.io/control-plane-ns","operator":"NotIn","values":["os-mesh"]}]},"policyTypes":["Ingress"],"ingress":[{"from":[{"podSelector":{}}]}]}`, string(raw))
}
