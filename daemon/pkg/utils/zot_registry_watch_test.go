package utils

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/dynamicinformer"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
)

func TestZotRegistryInformerChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: zotNamespace, Name: "zot"}}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: zotNamespace, Name: "zot-node-auth"},
		Data:       map[string][]byte{"password": []byte("first")},
	}
	kube := kubefake.NewSimpleClientset(service, secret)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{UserGVR: "UserList"})
	factory := dynamicinformer.NewDynamicSharedInformerFactory(dyn, 0)
	userInformer := factory.ForResource(UserGVR)
	informerMu.Lock()
	userLister, usersSynced = userInformer.Lister(), userInformer.Informer().HasSynced
	startZotRegistryInformers(kube, userInformer.Informer(), ctx.Done())
	informerMu.Unlock()
	defer func() {
		cancel()
		factory.Shutdown()
		informerMu.Lock()
		userLister, usersSynced, zotService, zotSecret = nil, nil, nil, nil
		informerMu.Unlock()
	}()
	factory.Start(ctx.Done())
	if !cache.WaitForCacheSync(ctx.Done(), usersSynced, zotService.HasSynced, zotSecret.HasSynced) {
		t.Fatal("Registry informers did not sync")
	}

	wait := func(match func(*ZotRegistryState) bool) {
		t.Helper()
		for {
			select {
			case <-ZotRegistryEvents():
				s, err := ReadZotRegistryState()
				if err != nil {
					t.Fatal(err)
				}
				if s != nil && match(s) {
					return
				}
			case <-ctx.Done():
				t.Fatal("Did not observe the expected Registry event")
			}
		}
	}
	wait(func(s *ZotRegistryState) bool { return s.Service != nil && s.Secret != nil })
	user := &unstructured.Unstructured{}
	user.SetAPIVersion(UserGVR.Group + "/" + UserGVR.Version)
	user.SetKind("User")
	user.SetName("alice")
	if _, err := dyn.Resource(UserGVR).Create(ctx, user, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	wait(func(s *ZotRegistryState) bool { return len(s.Users) == 1 && s.Users[0].GetName() == "alice" })
	secret = secret.DeepCopy()
	secret.Data["password"] = []byte("second")
	if _, err := kube.CoreV1().Secrets(zotNamespace).Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	wait(func(s *ZotRegistryState) bool {
		return s.Secret != nil && string(s.Secret.Data["password"]) == "second"
	})
	if err := dyn.Resource(UserGVR).Delete(ctx, "alice", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	wait(func(s *ZotRegistryState) bool { return len(s.Users) == 0 })
	if err := kube.CoreV1().Secrets(zotNamespace).Delete(ctx, secret.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	wait(func(s *ZotRegistryState) bool { return s.Secret == nil && s.Service != nil })
}
