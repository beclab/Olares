package v1alpha1

import (
	"bytetrade.io/web3os/bfl/pkg/constants"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"testing"
)

func TestTunnelHasNoLauncherToken(t *testing.T) {
	p := newDefaultReverseProxyAgentDeploymentApplyConfiguration().Spec.Template.Spec
	if p.ServiceAccountName == nil || *p.ServiceAccountName != "reverse-proxy-agent" || p.AutomountServiceAccountToken == nil || *p.AutomountServiceAccountToken {
		t.Fatal("the tunnel must not use the launcher identity")
	}
}

func TestTunnelUpgradePreservesConfiguration(t *testing.T) {
	oldName, oldNS := constants.Username, constants.Namespace
	constants.Username, constants.Namespace = "alice", "user-space-alice"
	t.Cleanup(func() { constants.Username, constants.Namespace = oldName, oldNS })
	for _, owner := range []string{"alice", "bob"} {
		d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: ReverseProxyAgentDeploymentName, Namespace: constants.Namespace, UID: "agent", ResourceVersion: "10", Labels: map[string]string{"app": ReverseProxyAgentDeploymentName, "applications.app.bytetrade.io/owner": owner}}}
		d.Spec.Template.Spec = core.PodSpec{ServiceAccountName: "bytetrade-controller", Containers: []core.Container{{Name: "agent", Args: []string{"existing-tunnel"}}}}
		k := fake.NewSimpleClientset(d)
		c := ReverseProxyConfigurator{kubeClient: k}
		err := c.reconcileTunnelIdentity(t.Context())
		if owner == "bob" {
			if err == nil || len(k.Actions()) != 1 {
				t.Fatal("foreign agent adopted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		k.ClearActions()
		if err := c.reconcileTunnelIdentity(t.Context()); err != nil || len(k.Actions()) != 1 {
			t.Fatal("migration is not idempotent", err)
		}
		updated, err := k.AppsV1().Deployments(constants.Namespace).Get(t.Context(), d.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		pod := updated.Spec.Template.Spec
		if pod.ServiceAccountName != ReverseProxyAgentDeploymentName || pod.AutomountServiceAccountToken == nil || *pod.AutomountServiceAccountToken || pod.Containers[0].Args[0] != "existing-tunnel" {
			t.Fatal("unexpected migration")
		}
	}
}
