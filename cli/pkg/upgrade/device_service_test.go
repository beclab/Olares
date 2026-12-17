package upgrade

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestDeviceServiceIsReadyBeforeTheFrameworkUpgradeAndMigratesAfterEverything(t *testing.T) {
	var names []string
	for _, tk := range AllTasks(getUpgraderByVersion(semver.MustParse("1.12.9"))) {
		names = append(names, tk.GetName())
	}
	index := func(name string) int {
		for i, n := range names {
			if n == name {
				return i
			}
		}
		t.Fatalf("no task %s", name)
		return -1
	}
	assert.Less(t, index("DeployDeviceService"), index("UpgradeSystemComponents"))
	order := []string{"UpgradeUserComponents", "EnsureSystemComponentsUpAndRunningAgain",
		"WaitForSessionProjection", "WaitForSessionTakeover", "ImportLegacyDevices", "EnableLLDAPSwitches"}
	for i := 1; i < len(order); i++ {
		assert.Less(t, index(order[i-1]), index(order[i]), "%s before %s", order[i-1], order[i])
	}
}

// The gated steps wait for components that have not shipped; until then they
// must do nothing, not even reach for a cluster.
func TestGatedDeviceStepsAreSkippedWhileTheirGatesAreOff(t *testing.T) {
	require.False(t, deviceUpgradeGates.projection)
	require.False(t, deviceUpgradeGates.takeover)
	require.False(t, deviceUpgradeGates.lldapSwitches)
	assert.NoError(t, new(waitForSessionProjection).Execute(nil))
	assert.NoError(t, new(waitForSessionTakeover).Execute(nil))
	assert.NoError(t, new(enableLLDAPSwitches).Execute(nil))
}

const frameworkManifest = `---
# Source: os-framework/templates/deploy/integration_deploy.yaml
apiVersion: v1
kind: Service
metadata:
  name: integration-provider-svc
  namespace: os-protected
---
# Source: os-framework/templates/deploy/device_deploy.yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: device
  namespace: os-framework
---
# Source: os-framework/templates/deploy/device_deploy.yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: device
---
# Source: os-framework/templates/deploy/device_deploy.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: device
  labels:
    app: device
---
# Source: os-framework/templates/deploy/auth_backend_identity.yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: authelia-backend
  namespace: os-framework
---
# Source: os-framework/templates/deploy/auth_backend_deploy.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: authelia-backend
  namespace: os-framework
`

func TestDeviceObjectsAreTakenFromTheFrameworkReleaseAndOwnedByIt(t *testing.T) {
	objs, err := deviceObjects(frameworkManifest)
	require.NoError(t, err)
	got := map[string]*unstructured.Unstructured{}
	for _, o := range objs {
		got[o.GetKind()+"/"+o.GetName()] = o
	}
	require.Len(t, got, 4)
	for _, key := range []string{"ServiceAccount/device", "ClusterRole/device", "Deployment/device", "ServiceAccount/authelia-backend"} {
		o, ok := got[key]
		require.True(t, ok, key)
		assert.Equal(t, "Helm", o.GetLabels()["app.kubernetes.io/managed-by"], key)
		assert.Equal(t, "os-framework", o.GetAnnotations()["meta.helm.sh/release-name"], key)
		assert.Equal(t, "os-framework", o.GetAnnotations()["meta.helm.sh/release-namespace"], key)
	}
	assert.Equal(t, "device", got["Deployment/device"].GetLabels()["app"])
	assert.Equal(t, "os-framework", got["Deployment/device"].GetNamespace())
	assert.Equal(t, "", got["ClusterRole/device"].GetNamespace())
}

func TestDeploymentReady(t *testing.T) {
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Generation: 2},
		Spec:       appsv1.DeploymentSpec{Replicas: ptr.To[int32](1)},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 2, UpdatedReplicas: 1, AvailableReplicas: 1, ReadyReplicas: 1},
	}
	assert.True(t, deploymentReady(d))
	d.Status.ObservedGeneration = 1
	assert.False(t, deploymentReady(d), "old generation")
	d.Status.ObservedGeneration = 2
	d.Status.ReadyReplicas = 0
	assert.False(t, deploymentReady(d), "not ready")
}

func iamUser(name string, ann map[string]string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion("iam.kubesphere.io/v1alpha2")
	u.SetKind("User")
	u.SetName(name)
	u.SetAnnotations(ann)
	return u
}

func usersClient(objs ...runtime.Object) *dynfake.FakeDynamicClient {
	return dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{iamUsersGVR: "UserList"}, objs...)
}

func TestSessionProjectionWaitsForEveryUser(t *testing.T) {
	ctx := context.Background()
	done := map[string]string{projectedAnnotation: "true"}
	err := checkSessionProjection(ctx, usersClient(iamUser("alice", done), iamUser("bob", nil)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bob")
	assert.NoError(t, checkSessionProjection(ctx, usersClient(iamUser("alice", done), iamUser("bob", done))))
}

func devicePod(name string, ready bool) *corev1.Pod {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: deviceNamespace, Labels: map[string]string{"app": "device"}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: status}}},
	}
}

func TestTakeoverIsCheckedInsideAReadyDevicePod(t *testing.T) {
	ctx := context.Background()
	kube := fake.NewClientset(devicePod("old", false), devicePod("cur", true))
	var ran string
	var cmd []string
	exec := func(_ context.Context, pod string, c []string) error { ran, cmd = pod, c; return nil }
	require.NoError(t, checkTakeover(ctx, kube, exec))
	assert.Equal(t, "cur", ran)
	assert.Equal(t, []string{"device", "takeover-status"}, cmd)

	notYet := func(context.Context, string, []string) error { return errors.New("exit code 1") }
	assert.Error(t, checkTakeover(ctx, kube, notYet))
	assert.Error(t, checkTakeover(ctx, fake.NewClientset(devicePod("old", false)), exec))
}

func deviceDeploymentObj() *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: deviceDeployment, Namespace: deviceNamespace},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name:  deviceContainer,
			Image: "beclab/device:9.9.9",
			Env:   []corev1.EnvVar{{Name: "PGHOST", Value: "pg"}},
		}}}}},
	}
}

func completeJobsOnCreate(kube *fake.Clientset, created *[]string) {
	kube.PrependReactor("create", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		job := action.(k8stesting.CreateAction).GetObject().(*batchv1.Job)
		*created = append(*created, job.Name)
		job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
		return false, nil, nil
	})
}

func TestLegacyDevicesAreImportedForActivatedUsers(t *testing.T) {
	ctx := context.Background()
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: settingsSecret, Namespace: "user-space-alice"}}
	kube := fake.NewClientset(deviceDeploymentObj(), secret)
	var created []string
	completeJobsOnCreate(kube, &created)

	err := importAllLegacyDevices(ctx, kube, usersClient(iamUser("alice", nil), iamUser("bob", nil)), time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, []string{"device-import-alice"}, created, "bob has no settings secret")

	job, err := kube.BatchV1().Jobs(deviceNamespace).Get(ctx, "device-import-alice", metav1.GetOptions{})
	require.NoError(t, err)
	spec := job.Spec.Template.Spec
	assert.Equal(t, deviceImportSA, spec.ServiceAccountName)
	assert.Equal(t, "beclab/device:9.9.9", spec.Containers[0].Image)
	assert.Equal(t, []string{"import-devices2", "--user", "alice"}, spec.Containers[0].Args)
	assert.Equal(t, "pg", spec.Containers[0].Env[0].Value)

	// A rerun finds the finished Job and creates nothing.
	require.NoError(t, importAllLegacyDevices(ctx, kube, usersClient(iamUser("alice", nil)), time.Millisecond))
	assert.Len(t, created, 1)
}

func TestAFailedImportJobIsReplaced(t *testing.T) {
	ctx := context.Background()
	failed := importJob("alice", &deviceDeploymentObj().Spec.Template.Spec.Containers[0])
	failed.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	kube := fake.NewClientset(failed)
	var created []string
	completeJobsOnCreate(kube, &created)

	job := importJob("alice", &deviceDeploymentObj().Spec.Template.Spec.Containers[0])
	require.Error(t, runImportJob(ctx, kube, job, time.Millisecond))
	require.NoError(t, runImportJob(ctx, kube, job, time.Millisecond))
	assert.Equal(t, []string{"device-import-alice"}, created)
}

func TestImportJobNameFitsALabel(t *testing.T) {
	long := "a123456789012345678901234567890123456789012345678901234567890"
	assert.LessOrEqual(t, len(importJobName(long)), 63)
	assert.Equal(t, "device-import-alice", importJobName("alice"))
}

func TestLLDAPSwitches(t *testing.T) {
	ctx := context.Background()
	kube := fake.NewClientset()
	require.NoError(t, setLLDAPSwitches(ctx, kube))
	cm, err := kube.CoreV1().ConfigMaps(lldapSwitchNamespace).Get(ctx, lldapSwitchesConfig, metav1.GetOptions{})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"store_token_text": "false", "writes_only_authelia": "true"}, cm.Data)

	cm.Data = map[string]string{"store_token_text": "true", "other": "x"}
	_, err = kube.CoreV1().ConfigMaps(lldapSwitchNamespace).Update(ctx, cm, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.NoError(t, setLLDAPSwitches(ctx, kube))
	cm, _ = kube.CoreV1().ConfigMaps(lldapSwitchNamespace).Get(ctx, lldapSwitchesConfig, metav1.GetOptions{})
	assert.Equal(t, map[string]string{"store_token_text": "false", "writes_only_authelia": "true", "other": "x"}, cm.Data)
}
