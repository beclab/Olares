package admission

import (
	"encoding/json"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	core "k8s.io/api/core/v1"
	"testing"
)

func TestSharedEntranceClassification(t *testing.T) {
	for label, expected := range map[bool]string{true: "true", false: "false"} {
		p := new(core.Pod)
		p.Labels = map[string]string{constants.AppSharedEntrancesLabel: "forged", "app": "example"}
		req := new(admission.AdmissionRequest)
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		req.Object.Raw = raw
		patch, err := patchSharedEntranceLabel(req, p, label)
		require.NoError(t, err)
		require.Contains(t, string(patch), expected)
		require.Equal(t, expected, p.Labels[constants.AppSharedEntrancesLabel])
		require.Equal(t, "example", p.Labels["app"])
		require.Empty(t, p.Spec.InitContainers)
	}
}
