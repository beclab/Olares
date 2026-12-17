//go:build accessenvtest

package projection

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestNetworkStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false)}
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	cfg.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	ctx := t.Context()
	h, _, want := inventory(t)
	ns, err := client.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: h.Name}}, metav1.CreateOptions{})
	require.NoError(t, err)
	h.UID = ns.UID
	c := testController{Client: client, Inventory: func(context.Context, string) (*Handoff, []net.NetworkPolicy, error) { return &h, want, nil }}
	policies := client.NetworkingV1().NetworkPolicies(ns.Name)
	legacy := networkPolicy(ns.Name, "legacy")
	legacy.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
	_, err = policies.Create(ctx, &legacy, metav1.CreateOptions{})
	require.NoError(t, err)
	runInventory(t, c, ns.Name)
	checkStoredBaseline(t, c, ns.Name)
	original, err := policies.Get(ctx, want[0].Name, metav1.GetOptions{})
	require.NoError(t, err)
	runInventory(t, c, ns.Name)
	again, err := policies.Get(ctx, want[0].Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, original.ResourceVersion, again.ResourceVersion)
	again.Spec.Ingress = []net.NetworkPolicyIngressRule{{}}
	_, err = policies.Update(ctx, again, metav1.UpdateOptions{})
	require.NoError(t, err)
	runInventory(t, c, ns.Name)
	checkStoredBaseline(t, c, ns.Name)
	outbound := networkPolicy(ns.Name, "existing-outbound")
	outbound.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeEgress}
	before, err := policies.Create(ctx, &outbound, metav1.CreateOptions{})
	require.NoError(t, err)
	runInventory(t, c, ns.Name)
	after, err := policies.Get(ctx, before.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, before, after)
}
