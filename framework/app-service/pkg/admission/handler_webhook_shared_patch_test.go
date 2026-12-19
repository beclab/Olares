package admission

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestSharedAppNeedsSidecarPatch(t *testing.T) {
	pod := &core.Pod{}
	pod.Spec.Containers = []core.Container{{Name: "workload", Image: "example:1"}}
	for _, enable := range []bool{true, true, false} {
		before, err := json.Marshal(pod)
		require.NoError(t, err)
		raw, err := patchSharedEntranceLabel(&admission.AdmissionRequest{Object: runtime.RawExtension{Raw: before}}, pod.DeepCopy(), enable)
		require.NoError(t, err)
		patch, err := jsonpatch.DecodePatch(raw)
		require.NoError(t, err)
		after, err := patch.Apply(before)
		require.NoError(t, err)
		var got core.Pod
		require.NoError(t, json.Unmarshal(after, &got))
		require.Equal(t, pod.Spec, got.Spec)
		require.Equal(t, enable, got.Labels[constants.AppSharedEntrancesLabel] == "true")
		pod = &got
	}
}
