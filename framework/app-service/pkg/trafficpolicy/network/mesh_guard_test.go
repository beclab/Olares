package network

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admissionregistration/v1"
	"sigs.k8s.io/yaml"
)

func TestMeshGuardDetectsChartDrift(t *testing.T) {
	b, err := os.ReadFile("../../../../../build/base-package/wizard/config/traffic-policy-controller/templates/controller.yaml")
	require.NoError(t, err)
	var p admission.ValidatingAdmissionPolicy
	for _, obj := range strings.Split(string(b), "\n---") {
		if strings.Contains(obj, "kind: ValidatingAdmissionPolicy\nmetadata:\n  name: "+meshGuard+"\n") {
			require.NoError(t, yaml.Unmarshal([]byte(strings.ReplaceAll(obj, "{{ $uid | quote }}", "control")), &p))
			break
		}
	}
	require.True(t, validGuard(&p, "controller", "installer"), "chart policy digest %s", writerPolicyDigest(&p, "controller", "installer"))
	prior := p.DeepCopy()
	for i := range prior.Spec.Variables {
		v := &prior.Spec.Variables[i]
		v.Expression = strings.ReplaceAll(v.Expression, ",'backup-cluster-view'", "")
	}
	require.NotEqual(t, p.Spec.Variables, prior.Spec.Variables)
	require.False(t, validGuard(prior, "controller", "installer"), "a guard without the Backup identity must be rejected")
	for name, mutate := range map[string]func(*admission.ValidatingAdmissionPolicy){
		"wrong scope": func(x *admission.ValidatingAdmissionPolicy) {
			s := admission.ClusterScope
			x.Spec.MatchConstraints.ResourceRules[0].Scope = &s
		},
		"narrowed resources": func(x *admission.ValidatingAdmissionPolicy) {
			x.Spec.MatchConstraints.ResourceRules[0].Resources = []string{"pods"}
		},
		"excluded workloads": func(x *admission.ValidatingAdmissionPolicy) {
			x.Spec.MatchConstraints.ExcludeResourceRules = x.Spec.MatchConstraints.ResourceRules
		},
		"disabled enrollment": func(x *admission.ValidatingAdmissionPolicy) {
			x.Spec.Variables[len(x.Spec.Variables)-1].Expression = "false"
		},
		"disabled validation": func(x *admission.ValidatingAdmissionPolicy) { x.Spec.Validations[0].Expression = "true" },
	} {
		t.Run(name, func(t *testing.T) {
			x := p.DeepCopy()
			mutate(x)
			require.False(t, validGuard(x, "controller", "installer"))
		})
	}
}
