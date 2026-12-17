package network_activation

import (
	"slices"
	"testing"
)

func TestRenewalIdentity(t *testing.T) {
	c := renewCertCronJob("user-space-alice", "1 2 3 4 ?")
	p := c.Spec.JobTemplate.Spec.Template
	if p.Spec.ServiceAccountName == nil || *p.Spec.ServiceAccountName != "bfl-cert-refresh" || p.Annotations["linkerd.io/inject"] != "enabled" || p.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
		t.Fatal("missing dedicated meshed identity")
	}
	if len(p.Spec.Containers) != 1 || !slices.Equal(p.Spec.Containers[0].Command, []string{"wget", "--header", "X-FROM-CRONJOB: true", "-qS", "-O", "/dev/null", "http://bfl.user-space-alice/bfl/backend/v1/re-download-cert"}) {
		t.Fatal("unexpected renewal call")
	}
}
