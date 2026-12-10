package utils

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	coreinformers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

const zotNamespace = "os-platform"

var (
	zotRegistryEvents = make(chan struct{}, 1)
	zotService        cache.SharedIndexInformer
	zotSecret         cache.SharedIndexInformer
)

type ZotRegistryState struct {
	Users   []*unstructured.Unstructured
	Service *corev1.Service
	Secret  *corev1.Secret
}

func ZotRegistryEvents() <-chan struct{} { return zotRegistryEvents }

func startZotRegistryInformers(kube kubernetes.Interface, users cache.SharedIndexInformer, stop <-chan struct{}) {
	filter := func(name string) func(*metav1.ListOptions) {
		return func(options *metav1.ListOptions) {
			options.FieldSelector = fields.OneTermEqualSelector("metadata.name", name).String()
		}
	}
	zotService = coreinformers.NewFilteredServiceInformer(kube, zotNamespace, 0, nil, filter("zot"))
	zotSecret = coreinformers.NewFilteredSecretInformer(kube, zotNamespace, 0, nil, filter("zot-node-auth"))
	notify := func() {
		select {
		case zotRegistryEvents <- struct{}{}:
		default:
		}
	}
	for _, informer := range []cache.SharedIndexInformer{users, zotService, zotSecret} {
		// All registrations happen before the informer is started.
		_, _ = informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    func(any) { notify() },
			UpdateFunc: func(any, any) { notify() },
			DeleteFunc: func(any) { notify() },
		})
	}
	go zotService.Run(stop)
	go zotSecret.Run(stop)
}

// ReadZotRegistryState reads only synced caches. Missing objects in a synced
// cache are authoritative; an informer restart is not a deletion.
func ReadZotRegistryState() (*ZotRegistryState, error) {
	startInformersIfNeeded()
	informerMu.Lock()
	defer informerMu.Unlock()
	if usersSynced == nil || !usersSynced() || zotService == nil || !zotService.HasSynced() ||
		zotSecret == nil || !zotSecret.HasSynced() {
		return nil, nil
	}
	var state ZotRegistryState
	service, exists, err := zotService.GetStore().GetByKey(zotNamespace + "/zot")
	if err != nil {
		return nil, fmt.Errorf("lookup zot Service: %w", err)
	}
	if exists {
		state.Service = service.(*corev1.Service)
	}
	secret, exists, err := zotSecret.GetStore().GetByKey(zotNamespace + "/zot-node-auth")
	if err != nil {
		return nil, fmt.Errorf("lookup zot node Secret: %w", err)
	}
	if exists {
		state.Secret = secret.(*corev1.Secret)
	}
	if state.Service == nil || state.Secret == nil {
		return &state, nil
	}
	users, err := userLister.List(labels.Everything())
	if err != nil {
		return nil, fmt.Errorf("list users for zot: %w", err)
	}
	for _, user := range users {
		state.Users = append(state.Users, user.(*unstructured.Unstructured))
	}
	return &state, nil
}
