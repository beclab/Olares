package utils

import (
	"testing"
	"time"

	bflconst "bytetrade.io/web3os/bfl/pkg/constants"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/cache"
)

func TestInstalledTimeFromOwner(t *testing.T) {
	index := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	informerMu.Lock()
	old, synced := userLister, usersSynced
	userLister = cache.NewGenericLister(index, schema.GroupResource{Group: "iam.kubesphere.io", Resource: "users"})
	usersSynced = func() bool { return true }
	informerMu.Unlock()
	t.Cleanup(func() { informerMu.Lock(); defer informerMu.Unlock(); userLister, usersSynced = old, synced })
	missing := func() {
		t.Helper()
		if got, err := GetTerminusInstalledTime(t.Context()); err != nil || got != nil {
			t.Fatalf("expected unknown installation time, got %v, %v", got, err)
		}
	}
	missing()
	u := new(unstructured.Unstructured)
	u.SetName("alice")
	u.SetAnnotations(map[string]string{bflconst.UserAnnotationOwnerRole: RoleOwner})
	if err := index.Add(u.DeepCopy()); err != nil {
		t.Fatal(err)
	}
	missing()
	u.SetCreationTimestamp(metav1.NewTime(time.Unix(1710000000, 0)))
	if err := index.Update(u); err != nil {
		t.Fatal(err)
	}
	if got, err := GetTerminusInstalledTime(t.Context()); err != nil || got == nil || *got != 1710000000 {
		t.Fatalf("wrong installation time %v, %v", got, err)
	}
}
