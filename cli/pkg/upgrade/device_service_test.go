package upgrade

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestAutheliaTakesOverAfterFrameworkAndBeforeUserUpgrade(t *testing.T) {
	for _, v := range []string{"1.12.9", "1.12.9-20261229"} {
		t.Run(v, func(t *testing.T) {
			plan, err := BuildPlan(semver.MustParse(v))
			require.NoError(t, err)
			counts := make(map[string]int)
			for _, stage := range plan.Stages {
				for _, name := range stage.Tasks {
					counts[name]++
				}
			}
			assert.NotContains(t, counts, "DeployDeviceService")
			for _, group := range []struct {
				stage string
				order []string
			}{
				{StageUpgradeCluster, []string{"UpgradeSystemComponents", "WaitForAutheliaReady", "UpgradeUserEnvs", "UpgradeUserComponents"}},
				{StageVerifyCluster, []string{"EnsureSystemComponentsUpAndRunningAgain", "WaitForSessionProjection", "WaitForSessionTakeover", "ImportLegacyDevices", "EnableLLDAPSwitches"}},
			} {
				stage, ok := plan.Stage(group.stage)
				require.True(t, ok)
				require.Equal(t, PlacementAdmin, stage.Placement)
				previous := -1
				for _, name := range group.order {
					require.Equal(t, 1, counts[name], name)
					index := slices.Index(stage.Tasks, name)
					require.Greater(t, index, previous, "%s in %s", name, group.stage)
					previous = index
				}
			}
		})
	}
}

func TestDeviceDailyUpgradeBoundary(t *testing.T) {
	target := semver.MustParse("1.12.9-20261229")
	require.True(t, getUpgraderByVersion(target).AddedBreakingChange())
	require.Equal(t, semver.MustParse("1.12.9-20261222"), getLastBreakingVersion(dailyUpgraders, target))
	require.Equal(t, target, getLastBreakingVersion(dailyUpgraders, semver.MustParse("1.12.9-20261230")))
}

func TestWaitForAutheliaReady(t *testing.T) {
	ctx := context.Background()
	require.Error(t, checkAutheliaReady(ctx, fake.NewClientset()))
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "authelia-backend", Namespace: deviceNamespace, Generation: 2},
		Spec:       appsv1.DeploymentSpec{Replicas: ptr.To[int32](1)},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1},
	}
	require.ErrorContains(t, checkAutheliaReady(ctx, fake.NewClientset(d)), "/readyz")
	d.Spec.Template.Spec.Containers = []corev1.Container{{
		Name: "authelia",
		ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{Path: "/readyz"},
		}},
	}}
	require.NoError(t, checkAutheliaReady(ctx, fake.NewClientset(d)))
	for name, change := range map[string]func(*appsv1.Deployment){
		"previous generation": func(d *appsv1.Deployment) { d.Status.ObservedGeneration-- },
		"pending takeover":    func(d *appsv1.Deployment) { d.Status.ReadyReplicas = 0 },
		"old replicas":        func(d *appsv1.Deployment) { d.Status.Replicas++ },
		"not updated":         func(d *appsv1.Deployment) { d.Status.UpdatedReplicas = 0 },
		"unavailable":         func(d *appsv1.Deployment) { d.Status.AvailableReplicas = 0 },
		"scaled down": func(d *appsv1.Deployment) {
			d.Spec.Replicas = ptr.To[int32](0)
			d.Status = appsv1.DeploymentStatus{ObservedGeneration: 2}
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := d.DeepCopy()
			change(candidate)
			require.Error(t, checkAutheliaReady(ctx, fake.NewClientset(candidate)))
		})
	}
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
	const key = "bytetrade.io/lldap-user-uuid"
	alice := iamUser("alice", map[string]string{key: "70fdc7c7-b099-3a9f-a0ce-916a88690cee"})
	for name, annotations := range map[string]map[string]string{
		"missing":       nil,
		"legacy marker": {"lldap.bytetrade.io/projected": "true"},
		"empty":         {key: ""},
		"invalid":       {key: "true"},
		"nil UUID":      {key: "00000000-0000-0000-0000-000000000000"},
		"compact":       {key: "70fdc7c7b0993a9fa0ce916a88690cee"},
		"uppercase":     {key: "70FDC7C7-B099-3A9F-A0CE-916A88690CEE"},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkSessionProjection(ctx, usersClient(alice, iamUser("bob", annotations)))
			require.ErrorContains(t, err, "bob")
			assert.NotContains(t, err.Error(), "alice")
		})
	}
	bob := iamUser("bob", map[string]string{key: "b5e06100-30a2-35a2-8a8b-48fc7cbdc00b"})
	require.NoError(t, checkSessionProjection(ctx, usersClient(alice, bob)))
	require.NoError(t, checkSessionProjection(ctx, usersClient()))
}

func deletingUsers(t *testing.T) (*unstructured.Unstructured, *unstructured.Unstructured) {
	t.Helper()
	bob := iamUser("bob", nil)
	now := metav1.Now()
	bob.SetDeletionTimestamp(&now)
	carol := iamUser("carol", map[string]string{userUUIDAnnotation: "invalid"})
	require.NoError(t, unstructured.SetNestedField(carol.Object, "Deleting", "status", "state"))
	return bob, carol
}

func TestSessionProjectionSkipsDeletingUsers(t *testing.T) {
	ctx := context.Background()
	bob, carol := deletingUsers(t)
	require.NoError(t, checkSessionProjection(ctx, usersClient(bob, carol)))
	alice := iamUser("alice", nil)
	require.EqualError(t, checkSessionProjection(ctx, usersClient(alice, bob, carol)), "1 User CRD(s) missing a valid LLDAP UUID: alice")
	alice.SetAnnotations(map[string]string{userUUIDAnnotation: "70fdc7c7-b099-3a9f-a0ce-916a88690cee"})
	require.NoError(t, checkSessionProjection(ctx, usersClient(alice, bob, carol)))
}

func TestSessionProjectionPropagatesListFailure(t *testing.T) {
	dyn := usersClient()
	expected := errors.New("cannot list users")
	dyn.PrependReactor("list", "users", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, expected
	})
	require.ErrorIs(t, checkSessionProjection(context.Background(), dyn), expected)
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

func TestLegacyDevicesSkipDeletingUsers(t *testing.T) {
	bob, carol := deletingUsers(t)
	dyn := usersClient(iamUser("alice", nil), bob, carol)
	objects := []runtime.Object{deviceDeploymentObj()}
	for _, name := range []string{"alice", "bob", "carol"} {
		objects = append(objects, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: settingsSecret, Namespace: "user-space-" + name}})
	}
	kube := fake.NewClientset(objects...)
	var created []string
	completeJobsOnCreate(kube, &created)
	require.NoError(t, importAllLegacyDevices(context.Background(), kube, dyn, time.Millisecond))
	assert.Equal(t, []string{"device-import-alice"}, created)
	for _, action := range kube.Actions() {
		if action.GetResource().Resource == "secrets" {
			assert.Equal(t, "user-space-alice", action.GetNamespace())
		}
	}
}

func TestLegacyDevicesRecheckUserBeforeImport(t *testing.T) {
	alice := iamUser("alice", nil)
	alice.SetUID("original")
	deleting := alice.DeepCopy()
	now := metav1.Now()
	deleting.SetDeletionTimestamp(&now)
	replaced := alice.DeepCopy()
	replaced.SetUID("replacement")
	unavailable := errors.New("cannot get user")
	for _, tc := range []struct {
		name    string
		current runtime.Object
		err     error
	}{
		{"deleting", deleting, nil},
		{"deleted", nil, apierrors.NewNotFound(iamUsersGVR.GroupResource(), "alice")},
		{"recreated", replaced, nil},
		{"unavailable", nil, unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dyn := usersClient(alice)
			dyn.PrependReactor("get", "users", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, tc.current, tc.err
			})
			kube := fake.NewClientset(deviceDeploymentObj(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: settingsSecret, Namespace: "user-space-alice"}})
			var created []string
			completeJobsOnCreate(kube, &created)
			err := importAllLegacyDevices(context.Background(), kube, dyn, time.Millisecond)
			if tc.err == unavailable {
				require.ErrorIs(t, err, unavailable)
			} else {
				require.NoError(t, err)
			}
			assert.Empty(t, created)
		})
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "lldap", Namespace: common.NamespaceOsPlatform, Generation: 3},
		Status:     appsv1.DeploymentStatus{ObservedGeneration: 3, Replicas: 1, ReadyReplicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1},
	}
	d.Spec.Template.Spec.Containers = []corev1.Container{
		{Name: "sidecar"},
		{Name: "lldap", Env: []corev1.EnvVar{{Name: "LLDAP_PASSWORD_UPDATE_ONLY", Value: "true"}, {Name: "LLDAP_DISABLE_LEGACY_TOKEN_LIST", Value: "false"}}},
	}
	kube := fake.NewClientset(d)
	for range 2 {
		require.NoError(t, setLLDAPSwitches(ctx, kube, time.Millisecond))
	}
	writes := 0
	for _, a := range kube.Actions() {
		require.Equal(t, "deployments", a.GetResource().Resource)
		if a.GetVerb() == "update" {
			writes++
		}
	}
	require.Equal(t, 1, writes)
	got, err := kube.AppsV1().Deployments(common.NamespaceOsPlatform).Get(ctx, "lldap", metav1.GetOptions{})
	require.NoError(t, err)
	require.Empty(t, got.Spec.Template.Spec.Containers[0].Env)
	require.ElementsMatch(t, []corev1.EnvVar{
		{Name: "LLDAP_PASSWORD_UPDATE_ONLY", Value: "true"},
		{Name: "LLDAP_DISABLE_LEGACY_TOKEN_LIST", Value: "true"},
		{Name: "LLDAP_AUTHELIA_SERVICE_ACCOUNT_ONLY", Value: "true"},
	}, got.Spec.Template.Spec.Containers[1].Env)

	// A retry with the right flags must still wait for the new generation.
	got.Generation++
	pending, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	defer stop()
	require.ErrorIs(t, setLLDAPSwitches(pending, fake.NewClientset(got), time.Millisecond), context.DeadlineExceeded)
	got.Spec.Template.Spec.Containers = got.Spec.Template.Spec.Containers[:1]
	require.ErrorContains(t, setLLDAPSwitches(ctx, fake.NewClientset(got), time.Millisecond), "no \"lldap\" container")
	require.Error(t, setLLDAPSwitches(ctx, fake.NewClientset(), time.Millisecond))
}
