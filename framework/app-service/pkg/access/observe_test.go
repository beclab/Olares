package access

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestObserveReceiver(t *testing.T) {
	r, live := receiverFixture()
	live.Namespace.Status.Phase = core.NamespaceActive
	p := &live.Pods[0]
	owner := func(kind, name string, uid types.UID) []metav1.OwnerReference {
		return []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: kind, UID: uid, Name: name, Controller: ptr.To(true)}}
	}
	sts := &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Namespace: r.Namespace, Name: "sts", UID: r.WorkloadUID}}
	rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: r.Namespace, Name: "rs", UID: "rs", OwnerReferences: owner("Deployment", "deploy", r.WorkloadUID)}}
	deploy := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: r.Namespace, Name: "deploy", UID: r.WorkloadUID}}
	p.OwnerReferences = owner("StatefulSet", "sts", r.WorkloadUID)
	p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "linkerd-proxy", ContainerID: "current", Ready: true, State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	e := Evidence{p.UID: "current"}
	var readErr error
	var partial bool
	run := func(ok bool, expected error) {
		t.Helper()
		k := fake.NewClientset(&live.Namespace, &live.Account, &live.Service, rs, deploy, sts)
		k.PrependReactor("list", "pods", func(kt.Action) (bool, runtime.Object, error) {
			if readErr != nil {
				return true, nil, readErr
			}
			return true, &core.PodList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: live.Pods}, nil
		})
		k.PrependReactor("list", "endpointslices", func(kt.Action) (bool, runtime.Object, error) {
			list := &discovery.EndpointSliceList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: live.Slices}
			if partial {
				list.Continue = "more"
			}
			return true, list, nil
		})
		got, valid, err := r.Observe(t.Context(), k, e)
		if partial {
			require.ErrorContains(t, err, "incomplete")
		} else {
			require.ErrorIs(t, err, expected)
		}
		require.Equal(t, ok, valid)
		if ok {
			require.NoError(t, r.Validate(desktopRelease(t).Set, got))
		}
	}
	run(true, nil)
	p.OwnerReferences = owner("ReplicaSet", "rs", "rs")
	run(true, nil)
	partial = true
	run(false, nil)
	partial = false
	readErr = errors.New("offline")
	run(false, readErr)
	readErr = nil
	deploy.UID = "replaced"
	run(false, nil)
	deploy.UID = r.WorkloadUID
	rs.UID = "replaced"
	run(false, nil)
	rs.UID = "rs"
	e[p.UID] = "previous"
	run(false, nil)
	e[p.UID] = "current"
	p.Annotations = map[string]string{"config.linkerd.io/skip-outbound-ports": "6755"}
	run(false, nil)
	p.Annotations = nil
	live.Pods = append(live.Pods, core.Pod{Spec: core.PodSpec{ServiceAccountName: r.Account}})
	run(false, nil)
	live.Pods[1].Spec.ServiceAccountName = "unrelated"
	run(true, nil)
	live.Account.UID = "other"
	run(false, nil)
	live.Account.UID = r.AccountUID
	live.Namespace.UID = "other"
	run(false, nil)
}
