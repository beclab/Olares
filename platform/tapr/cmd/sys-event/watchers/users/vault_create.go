package users

import (
	"context"
	"errors"
	"time"

	aprv1 "bytetrade.io/web3os/tapr/pkg/apis/apr/v1alpha1"
	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
)

const (
	vaultNamespace    = "os-protected"
	vaultRegistration = "infisical-user-create-cb"
	maxVaultRetries   = 20
)

type vaultSender func(context.Context, string, string, *kubesphere.User) error

type vaultKey struct {
	name               string
	user, registration types.UID
}

// The existing watches deliver initial Added events in either order. Only
// the watch loop updates this index. Queue each pair when its second UID arrives.
type vaultCreates struct {
	queue        workqueue.RateLimitingInterface
	users        map[string]types.UID
	registration types.UID
}

func (v *vaultCreates) user(u *kubesphere.User) {
	if u.Name == "" || u.UID == "" || u.DeletionTimestamp != nil || v.users[u.Name] == u.UID {
		return
	}
	v.users[u.Name] = u.UID
	if v.registration != "" {
		v.queue.Add(vaultKey{u.Name, u.UID, v.registration})
	}
}

func vaultSubscriber(cb *aprv1.SysEventRegistry) bool {
	return cb.Namespace == vaultNamespace && cb.Name == vaultRegistration
}

func validVaultCreate(cb *aprv1.SysEventRegistry) bool {
	return vaultSubscriber(cb) && cb.UID != "" && cb.DeletionTimestamp == nil &&
		cb.Spec.Type == aprv1.Subscriber && cb.Spec.Event == aprv1.UserCreate && cb.Spec.Callback == vaultBaseURL+"create"
}

func (v *vaultCreates) registry(event watch.EventType, cb *aprv1.SysEventRegistry) {
	if event == watch.Deleted || !validVaultCreate(cb) {
		if v.registration == cb.UID {
			v.registration = ""
		}
		return
	}
	if cb.UID != v.registration {
		v.registration = cb.UID
		for name, uid := range v.users {
			v.queue.Add(vaultKey{name, uid, cb.UID})
		}
	}
}

// Slow callbacks must not block the event loop or the shared DNS worker.
func (w *watcher) runVaultCreates(q workqueue.RateLimitingInterface, send vaultSender) {
	for {
		item, stop := q.Get()
		if stop {
			return
		}
		ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
		err := w.syncVaultCreate(ctx, item.(vaultKey), send)
		cancel()
		switch {
		case err == nil || w.ctx.Err() != nil:
			q.Forget(item)
		case q.NumRequeues(item) >= maxVaultRetries:
			klog.ErrorS(err, "Vault provisioning retries exhausted")
			q.Forget(item)
		default:
			q.AddRateLimited(item)
		}
		q.Done(item)
	}
}

func (w *watcher) syncVaultCreate(ctx context.Context, key vaultKey, send vaultSender) error {
	cb, err := w.aprClient.AprV1alpha1().SysEventRegistries(vaultNamespace).Get(ctx, vaultRegistration, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return errors.New("cannot read vault registration")
	}
	if cb.UID != key.registration || !validVaultCreate(cb) {
		return nil
	}
	obj, err := w.dynamicClient.Resource(schemeGroupVersionResource).Get(ctx, key.name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return errors.New("cannot read vault user")
	}
	if key.user == "" || obj.GetName() != key.name || obj.GetDeletionTimestamp() != nil || obj.GetUID() != key.user {
		return nil
	}
	var u kubesphere.User
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &u); err != nil {
		return errors.New("invalid vault user")
	}
	return send(ctx, cb.Spec.Callback, "create", &u)
}
