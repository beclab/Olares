package webhook

import (
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	"testing"
)

func TestLegacyMountDeniedEvenBeforeCreation(t *testing.T) {
	p := new(core.Pod)
	p.Spec.Volumes = []core.Volume{{Name: constants.MeshInCertsVolumeName, VolumeSource: core.VolumeSource{Secret: &core.SecretVolumeSource{SecretName: constants.MeshInTLSSecretNamePrefix + "alice"}}}}
	if ok, code := new(Webhook).ValidateTLSReplicaMount(t.Context(), p, "app-alice"); ok || code != codeTLSReplicaMountDenied {
		t.Fatal("old mount accepted")
	}
}
