package trafficpolicy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestColdStartRequiresCNIThenCurrentController(t *testing.T) {
	ctx := t.Context()
	k := fake.NewClientset()
	require.ErrorContains(t, CheckPrerequisites(ctx, k), "policy agent")
	_, err := k.AppsV1().DaemonSets("kube-system").Create(ctx, &apps.DaemonSet{
		ObjectMeta: meta.ObjectMeta{Name: "calico-node", Namespace: "kube-system", Generation: 1},
		Status:     apps.DaemonSetStatus{ObservedGeneration: 1, DesiredNumberScheduled: 1, NumberReady: 1}}, meta.CreateOptions{})
	require.NoError(t, err)
	require.Error(t, CheckPrerequisites(ctx, k))
	_, err = k.AppsV1().Deployments("kube-system").Create(ctx, &apps.Deployment{
		ObjectMeta: meta.ObjectMeta{Name: "coredns", Namespace: "kube-system"},
		Status:     apps.DeploymentStatus{AvailableReplicas: 1}}, meta.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, WaitPrerequisites(ctx, k))
	k.PrependReactor("create", "selfsubjectreviews", func(kt.Action) (bool, runtime.Object, error) {
		return true, &auth.SelfSubjectReview{Status: auth.SelfSubjectReviewStatus{UserInfo: auth.UserInfo{Username: "system:admin"}}}, nil
	})
	for _, resource := range []string{"namespaces", "serviceaccounts"} {
		k.PrependReactor("create", resource, func(a kt.Action) (bool, runtime.Object, error) {
			o := a.(kt.CreateAction).GetObject().(meta.Object)
			o.SetUID(types.UID(o.GetName() + "-id"))
			return false, nil, nil
		})
	}
	image := "beclab/app-service@sha256:" + strings.Repeat("a", 64)
	r, err := Prepare(ctx, k, image)
	require.NoError(t, err)
	retry, err := Prepare(ctx, k, image)
	require.NoError(t, err)
	require.Equal(t, r.uid, retry.uid)
	require.Equal(t, r.account, retry.account)
	require.NotEqual(t, r.revision, retry.revision)
	require.Error(t, r.ready(ctx, k))
	d := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: Name, Namespace: Namespace, Generation: 1, Annotations: map[string]string{
		installation: string(r.uid), "meta.helm.sh/release-name": Chart, "meta.helm.sh/release-namespace": Namespace}},
		Status: apps.DeploymentStatus{ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}}
	d.Spec.Replicas = ptr.To(int32(1))
	d.Spec.Strategy.Type = apps.RecreateDeploymentStrategyType
	d.Spec.Template.Spec.ServiceAccountName = Name
	d.Spec.Template.Spec.Containers = []core.Container{{
		Image: image, Command: []string{"/traffic-policy-controller"},
		Env: []core.EnvVar{{Name: "EXECUTOR_UID", Value: string(r.account)}, {Name: "TRAFFIC_INSTALLATION_UID", Value: string(r.uid)},
			{Name: "RELEASE_REVISION", Value: r.revision}, {Name: "HELM_INSTALLER", Value: r.installer}},
		ReadinessProbe: &core.Probe{ProbeHandler: core.ProbeHandler{HTTPGet: &core.HTTPGetAction{Path: "/readyz", Port: intstr.FromInt32(8081)}}},
	}}
	_, err = k.AppsV1().Deployments(Namespace).Create(ctx, d, meta.CreateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, retry.ready(ctx, k), "stale")
	require.NoError(t, r.Wait(ctx, k))
	root := t.TempDir()
	deploy := filepath.Join(root, "os-framework", "templates", "deploy")
	require.NoError(t, os.MkdirAll(deploy, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "traffic-controller.yaml"), []byte("controller"), 0600))
	require.Error(t, r.BindFramework(root))
	require.NoError(t, os.WriteFile(filepath.Join(deploy, "entry-channel.yaml"), []byte("entry"), 0600))
	require.NoError(t, r.BindFramework(root))
	require.Equal(t, map[string]any{"traffic": map[string]any{"uid": string(r.uid)}}, r.FrameworkValues())
	require.Equal(t, true, r.PlatformValues()["trafficMiddleware"])
	cm := handoffStatus()
	cm.Annotations = map[string]string{installation: string(r.uid), "revision": r.revision}
	_, err = k.CoreV1().ConfigMaps(Namespace).Create(ctx, cm, meta.CreateOptions{})
	require.NoError(t, err)
	require.Error(t, retry.Complete(ctx, k))
	require.NoError(t, r.Complete(ctx, k))
	status, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, cm.Name, meta.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, r.revision, status.Annotations["access.olares.io/helm-complete"])
}
