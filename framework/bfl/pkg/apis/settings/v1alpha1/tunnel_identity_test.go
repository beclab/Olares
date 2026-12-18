package v1alpha1

import (
	"encoding/json"
	"testing"

	"bytetrade.io/web3os/bfl/pkg/constants"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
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

func TestTunnelLifecycle(t *testing.T) {
	oldName, oldNS := constants.Username, constants.Namespace
	constants.Username, constants.Namespace = "alice", "user-space-alice"
	t.Cleanup(func() { constants.Username, constants.Namespace = oldName, oldNS })
	k := fake.NewSimpleClientset()
	c := ReverseProxyConfigurator{kubeClient: k}
	ctx := t.Context()
	ds := k.AppsV1().Deployments(constants.Namespace)
	k.PrependReactor("patch", "deployments", func(a kt.Action) (bool, runtime.Object, error) {
		var d apps.Deployment
		if err := json.Unmarshal(a.(kt.PatchAction).GetPatch(), &d); err != nil {
			t.Fatal(err)
		}
		if d.Spec.Template.Spec.ServiceAccountName != "reverse-proxy-agent" || d.Spec.Template.Spec.AutomountServiceAccountToken == nil || *d.Spec.Template.Spec.AutomountServiceAccountToken {
			t.Fatal("unsafe tunnel")
		}
		live, err := k.Tracker().Get(a.GetResource(), constants.Namespace, d.Name)
		if apierrors.IsNotFound(err) {
			d.UID = "new"
			d.ResourceVersion = "1"
			return true, &d, k.Tracker().Create(a.GetResource(), &d, d.Namespace)
		}
		if err != nil || d.ResourceVersion != live.(*apps.Deployment).ResourceVersion || d.UID != live.(*apps.Deployment).UID {
			t.Fatal("unguarded tunnel update", err)
		}
		return true, &d, k.Tracker().Update(a.GetResource(), &d, d.Namespace)
	})
	run := func(mode string) {
		d := newDefaultReverseProxyAgentDeploymentApplyConfiguration()
		if mode == "frp" {
			setReverseProxyAgentDeploymentToFRP(d, FRPConfig{FRPServer: "example.test"})
		} else {
			setReverseProxyAgentDeploymentToCloudFlare(d, "fixture")
		}
		if err := c.applyTunnel(ctx, d); err != nil {
			t.Fatal(err)
		}
		live, err := ds.Get(ctx, ReverseProxyAgentDeploymentName, metav1.GetOptions{})
		if err != nil || len(live.Spec.Template.Spec.Containers[0].Args) == 0 {
			t.Fatal("tunnel not applied", err)
		}
	}
	run("frp")
	run("cloudflare")
	if err := c.deleteTunnel(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ds.Get(ctx, ReverseProxyAgentDeploymentName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("tunnel not deleted")
	}
	if err := c.deleteTunnel(ctx); err != nil {
		t.Fatal(err)
	}
	run("frp")
	replaced, err := ds.Get(ctx, ReverseProxyAgentDeploymentName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	replaced.Labels["applications.app.bytetrade.io/owner"] = "bob"
	if _, err = ds.Update(ctx, replaced, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if c.applyTunnel(ctx, newDefaultReverseProxyAgentDeploymentApplyConfiguration()) == nil || c.deleteTunnel(ctx) == nil {
		t.Fatal("foreign deployment changed")
	}
}
