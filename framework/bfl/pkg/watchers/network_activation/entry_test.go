package network_activation

import (
	v1alpha1client "bytetrade.io/web3os/bfl/pkg/client/clientset/v1alpha1"
	"bytetrade.io/web3os/bfl/pkg/constants"
	iam "github.com/beclab/api/iam/v1alpha2"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestEntryUpgrade(t *testing.T) {
	image := "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64)
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "l4-bfl-proxy", Namespace: "os-network", UID: "d", ResourceVersion: "1", Labels: map[string]string{"app": "l4-bfl-proxy", "tier": "bfl"}}}
	d.Spec.Template.Spec = core.PodSpec{ServiceAccountName: "os-network-internal", HostNetwork: true, Containers: []core.Container{{Name: "proxy", Command: []string{"/l4-bfl-proxy"}, Env: []core.EnvVar{{Name: "NODE_IP"}}}}}
	if _, err := upgradeEntry(d, "beclab/l4-bfl-proxy:latest"); err == nil {
		t.Fatal("unreviewed image")
	}
	foreign := d.DeepCopy()
	foreign.Spec.Template.Spec.ServiceAccountName = "unrelated"
	if _, err := upgradeEntry(foreign, image); err == nil {
		t.Fatal("adopted a foreign proxy")
	}
	old := d.DeepCopy()
	old.Spec.Template.Spec.Containers[0].Image = "beclab/l4-bfl-proxy:other"
	t.Setenv("TRAFFIC_ENTRY_L4_TAG", "beclab/l4-bfl-proxy:v1")
	if _, err := upgradeEntry(old, image); err == nil || old.Spec.Template.Spec.Containers[0].Image != "beclab/l4-bfl-proxy:other" {
		t.Fatal("BFL replaced the CLI image")
	}
	d.Spec.Template.Spec.Containers[0].Image = image
	tagged := d.DeepCopy()
	tagged.Spec.Template.Spec.Containers[0].Image = "beclab/l4-bfl-proxy:v1"
	for _, want := range []bool{true, false} {
		changed, err := upgradeEntry(tagged, image)
		spec := tagged.Spec.Template.Spec
		if err != nil || changed != want || spec.Containers[0].Image != "beclab/l4-bfl-proxy:v1" || spec.ServiceAccountName != "l4-bfl-proxy" || len(spec.Containers[0].Env) != 2 {
			t.Fatal("tagged upgrade must only migrate the Entry identity")
		}
	}
	for _, want := range []bool{true, false} {
		changed, err := upgradeEntry(d, image)
		p := d.Spec.Template.Spec
		if err != nil || changed != want || p.Containers[0].Image != image || p.ServiceAccountName != "l4-bfl-proxy" || len(p.Containers[0].Env) != 2 || p.Containers[0].Env[1].Value != "true" || d.ResourceVersion != "1" {
			t.Fatal("incorrect or unstable Entry transition")
		}
	}
	d.Spec.Template.Spec.Containers[0].Env = append(d.Spec.Template.Spec.Containers[0].Env, core.EnvVar{Name: "TRAFFIC_ENTRY_MTLS", Value: "false"})
	if _, err := upgradeEntry(d, image); err == nil {
		t.Fatal("ambiguous Entry mode")
	}
}

type entryClient struct {
	v1alpha1client.ClientInterface
	k kubernetes.Interface
}

func (c entryClient) Kubernetes() kubernetes.Interface { return c.k }

func TestPinnedEntryUpgrade(t *testing.T) {
	old := constants.Username
	constants.Username = "alice"
	t.Cleanup(func() { constants.Username = old })
	t.Setenv("TRAFFIC_ENTRY_DEPLOYMENT_UID", "original")
	t.Setenv("TRAFFIC_ENTRY_L4_IMAGE", "beclab/l4-bfl-proxy@sha256:"+strings.Repeat("a", 64))
	t.Setenv("L4_PROXY_NAMESPACE", "os-network")
	u := &iam.User{ObjectMeta: metav1.ObjectMeta{Name: "alice", Annotations: map[string]string{
		constants.UserAnnotationIsEphemeral: "false", constants.UserAnnotationZoneKey: "example.test",
		constants.UserTerminusWizardStatus: string(constants.Completed),
	}}}
	if !reconcileExistingEntry(u) {
		t.Fatal("completed installation skipped")
	}
	u.Annotations[constants.UserAnnotationIsEphemeral] = "true"
	if reconcileExistingEntry(u) {
		t.Fatal("ephemeral owner admitted")
	}
	k := fake.NewSimpleClientset()
	s := Subscriber{client: entryClient{k: k}}
	check := func() {
		k.ClearActions()
		if s.ensureL4ProxyDeployment(t.Context()) == nil || len(k.Actions()) != 1 || k.Actions()[0].GetVerb() != "get" {
			t.Fatal("unsafe adoption")
		}
	}
	check()
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "l4-bfl-proxy", Namespace: "os-network", UID: "replacement", ResourceVersion: "1", Labels: map[string]string{"app": "l4-bfl-proxy", "tier": "bfl"}}}
	d.Spec.Template.Spec = core.PodSpec{ServiceAccountName: "os-network-internal", HostNetwork: true, Containers: []core.Container{{Name: "proxy", Command: []string{"/l4-bfl-proxy"}}}}
	d.Spec.Template.Spec.Containers[0].Image = "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64)
	ds := k.AppsV1().Deployments(d.Namespace)
	if _, err := ds.Create(t.Context(), d, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	check()
	t.Setenv("TRAFFIC_ENTRY_DEPLOYMENT_UID", "replacement")
	k.ClearActions()
	if s.ensureL4ProxyDeployment(t.Context()) == nil || len(k.Actions()) != 2 || k.Actions()[1].GetVerb() != "update" {
		t.Fatal("missing guarded update")
	}
	check()
	live, err := ds.Get(t.Context(), d.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	live.Status = apps.DeploymentStatus{ObservedGeneration: live.Generation, AvailableReplicas: 1, UpdatedReplicas: 1, Replicas: 1}
	if _, err = ds.UpdateStatus(t.Context(), live, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = s.ensureL4ProxyDeployment(t.Context()); err != nil {
		t.Fatal(err)
	}
}
