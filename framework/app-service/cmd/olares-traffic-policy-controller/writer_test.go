package main

import (
	"context"
	"strings"
	"testing"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	coord "k8s.io/api/coordination/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func verifyProjectionWriter(t *testing.T, ctx context.Context, cfg, holderConfig *rest.Config, admin client.Client) {
	t.Helper()
	var lease coord.Lease
	require.EventuallyWithT(t, func(t *assert.CollectT) {
		if assert.NoError(t, admin.Get(ctx, client.ObjectKey{Namespace: "os-app-access", Name: "olares-traffic-policy-writer"}, &lease)) {
			assert.NotNil(t, lease.Spec.HolderIdentity)
		}
	}, 30*time.Second, 100*time.Millisecond)
	config, _ := boundPolicyPod(t, ctx, cfg, admin, "contender-fixture")
	writer, err := client.New(config, client.Options{})
	require.NoError(t, err)
	server := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"app": "fixture"}}, "port": int64(9090), "proxyProtocol": "HTTP/1", "accessPolicy": "deny"}}}
	server.SetGroupVersionKind(schema.GroupVersionKind{Group: "policy.linkerd.io", Version: "v1beta3", Kind: "Server"})
	server.SetName("writer-probe")
	server.SetNamespace("os-gateway")
	require.ErrorContains(t, admin.Create(ctx, server.DeepCopy(), client.DryRunAll), "Only the traffic policy controller may change Linkerd policy")
	require.NoError(t, writer.Create(ctx, server.DeepCopy(), client.DryRunAll))
	server.SetLabels(map[string]string{catalog.OwnerLabel: "access-policy"})
	err = writer.Create(ctx, server.DeepCopy(), client.DryRunAll)
	require.ErrorContains(t, err, "holds the policy writer Lease")
	holder, err := client.New(holderConfig, client.Options{})
	require.NoError(t, err)
	require.NoError(t, holder.Create(ctx, server.DeepCopy(), client.DryRunAll))
	server.SetNamespace("default")
	err = writer.Create(ctx, server.DeepCopy(), client.DryRunAll)
	require.True(t, apierrors.IsForbidden(err), "unexpected cluster-wide mesh write grant: %v", err)
}

func boundPolicyPod(t *testing.T, ctx context.Context, cfg *rest.Config, admin client.Client, name string) (*rest.Config, string) {
	t.Helper()
	kube, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "kube-system"}, Spec: core.PodSpec{ServiceAccountName: catalog.Owner, Containers: []core.Container{{Name: "fixture", Image: "fixture"}}}}
	require.NoError(t, admin.Create(ctx, pod))
	token, err := kube.CoreV1().ServiceAccounts(pod.Namespace).CreateToken(ctx, catalog.Owner, &auth.TokenRequest{Spec: auth.TokenRequestSpec{BoundObjectRef: &auth.BoundObjectReference{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}}}, meta.CreateOptions{})
	require.NoError(t, err)
	config := rest.AnonymousClientConfig(cfg)
	config.BearerToken = token.Status.Token

	return config, string(pod.UID)
}

func verifyBaselineReceipt(t *testing.T, ctx context.Context, cfg *rest.Config, admin client.Client) {
	t.Helper()
	var dep apps.Deployment
	require.NoError(t, admin.Get(ctx, client.ObjectKey{Namespace: "kube-system", Name: catalog.Owner}, &dep))
	dep.Status = apps.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}
	require.NoError(t, admin.Status().Update(ctx, &dep))
	var record core.ConfigMap
	require.NoError(t, admin.Get(ctx, client.ObjectKey{Namespace: dep.Namespace, Name: catalog.Owner}, &record))
	record.Data = map[string]string{"baseline-ready": "forged"}
	require.Eventually(t, func() bool {
		err := admin.Update(ctx, record.DeepCopy(), client.DryRunAll)
		return err != nil && strings.Contains(err.Error(), "Only the traffic policy controller may publish installation observations")
	}, 10*time.Second, 100*time.Millisecond)
	kube, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	probe, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	require.NoError(t, observation.Wait(probe, kube, "baseline", ""))
}

func verifyLegacyReview(t *testing.T, ctx context.Context, cfg *rest.Config) {
	kube, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	probe, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	decision, err := observation.Decide(probe, kube, observation.Review{Check: "legacy-vault", Name: "fixture-missing"})
	require.NoError(t, err)
	require.Equal(t, "missing", decision)
	// The historical release gate can return a decision, never arbitrary resources.
	_, err = observation.Decide(probe, kube, observation.Review{Check: "unknown"})
	require.ErrorContains(t, err, "conflicts")
}
