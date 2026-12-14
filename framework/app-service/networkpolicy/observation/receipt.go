package observation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	informers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
)

var tenantChecks = []string{"direct-auth", "tenant-activation", "launcher", "launcher-api", "app-list", "tenant-workloads"}

func WaitTenant(ctx context.Context, cfg *rest.Config, check, space string) error {
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err = Wait(ctx, kube, check, space); err != nil {
		return fmt.Errorf("%w: %w", launcher.ErrLauncherPending, err)
	}
	return nil
}

// Wait requests a fresh observation over the Kubernetes API. A successful
// earlier install, an old replica, or an unresponsive writer cannot release it.
func Wait(ctx context.Context, kube kubernetes.Interface, check, space string) error {
	tenantCheck := slices.Contains(tenantChecks, check)
	_, hexErr := hex.DecodeString(space)
	framework := slices.Contains(frameworkChecks, check) && len(space) == 64 && hexErr == nil
	if !(framework || (check == "baseline" || check == "jwks" || check == "tapr" || check == "platform-owned" || check == "market-lifecycle") && space == "" || (check == "wizard" || tenantCheck) && catalog.WizardNamespace(space)) {
		return fmt.Errorf("invalid traffic policy observation")
	}
	ns := "kube-system"
	if tenantCheck {
		ns = space
	}
	api := kube.CoreV1().ConfigMaps(ns)
	var token, pending string
	err := wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		dep, err := kube.AppsV1().Deployments("kube-system").Get(ctx, catalog.Owner, metav1.GetOptions{})
		pending = "current controller replica"
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if dep.DeletionTimestamp != nil || dep.Status.ObservedGeneration != dep.Generation || dep.Status.ReadyReplicas != 1 || dep.Status.UpdatedReplicas != 1 {
			return false, nil
		}
		pending = check + " policy observation"
		record, err := api.Get(ctx, catalog.Owner, metav1.GetOptions{})
		if tenantCheck && apierrors.IsNotFound(err) {
			_, err = api.Create(ctx, &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: catalog.Owner, Namespace: space}}, metav1.CreateOptions{})
			if err == nil || apierrors.IsAlreadyExists(err) {
				return false, nil
			}
		}
		if err != nil {
			return false, err
		}
		if record.DeletionTimestamp != nil {
			return false, fmt.Errorf("observation record is terminating")
		}
		request, ready := record.Data[check+"-request"], record.Data[check+"-ready"]
		writer := string(dep.UID)
		for _, container := range dep.Spec.Template.Spec.Containers {
			if container.Name != "controller" || !slices.ContainsFunc(container.Env, func(v core.EnvVar) bool { return v.Name == platform.RequiredEnv && v.Value == "true" }) {
				continue
			}
			data, e := kube.Discovery().RESTClient().Get().AbsPath("/apis", platform.Resource.Group, platform.Resource.Version, platform.Resource.Resource, platform.Name).SetHeader("Accept", "application/json").DoRaw(ctx)
			if e != nil {
				return false, e
			}
			root := &unstructured.Unstructured{}
			if e = root.UnmarshalJSON(data); e != nil {
				return false, e
			}
			epoch, e := platform.CompiledEpoch(root)
			if e != nil || epoch == "" {
				pending = "current platform selection"
				return false, nil
			}
			writer += ":" + epoch
		}
		scope := fmt.Sprintf("%s/%d/%s/", writer, dep.Generation, space)
		if token != "" && strings.HasPrefix(token, scope) && ready == token {
			return true, nil
		}
		if request != "" && request != ready && strings.HasPrefix(request, scope) && len(request) == len(scope)+36 {
			token = request
			return false, nil
		}
		token = scope + string(uuid.NewUUID())
		if record.Data == nil {
			record.Data = map[string]string{}
		}
		record.Data[check+"-request"] = token
		_, err = api.Update(ctx, record, metav1.UpdateOptions{})
		if apierrors.IsConflict(err) {
			return false, nil
		}
		return false, err
	})
	if err != nil {
		return fmt.Errorf("waiting for %s: %w", pending, err)
	}
	return nil
}

// Run watches only the reserved ConfigMap name. A pending install is retried
// when its dependencies change asynchronously; idle tenants generate no requests.
func Run(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, tenant func(context.Context, string, string) error) error {
	q := workqueue.NewTypedRateLimitingQueue(workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, 5*time.Second))
	defer q.ShutDown()
	informer := informers.NewFilteredConfigMapInformer(kube, metav1.NamespaceAll, 0, cache.Indexers{}, func(opts *metav1.ListOptions) {
		opts.FieldSelector = fields.OneTermEqualSelector("metadata.name", catalog.Owner).String()
	})
	enqueue := func(obj any) {
		cm := obj.(*core.ConfigMap)
		if cm.Namespace == "kube-system" || catalog.WizardNamespace(cm.Namespace) {
			q.Add(cm.Namespace + "/" + cm.Name)
		}
	}
	if _, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: enqueue, UpdateFunc: func(_, cur any) { enqueue(cur) }}); err != nil {
		return err
	}
	go informer.Run(ctx.Done())
	if !cache.WaitForCacheSync(ctx.Done(), informer.HasSynced) {
		return ctx.Err()
	}
	stop := context.AfterFunc(ctx, q.ShutDown)
	defer stop()
	for {
		key, closed := q.Get()
		if closed {
			return nil
		}
		obj, exists, err := informer.GetStore().GetByKey(key)
		if err == nil && exists {
			cm := obj.(*core.ConfigMap).DeepCopy()
			err = observe(ctx, kube, dc, cm, tenant)
			if err == nil && pending(cm) {
				q.AddAfter(key, 2*time.Second)
			}
		}
		if err == nil {
			q.Forget(key)
		} else if ctx.Err() == nil {
			if q.NumRequeues(key) == 0 {
				klog.Warningf("Policy observation %s: %v", key, err)
			}
			q.AddRateLimited(key)
		}
		q.Done(key)
	}
}

func pending(cm *core.ConfigMap) bool {
	for k, v := range cm.Data {
		if check, ok := strings.CutSuffix(k, "-request"); ok && v != cm.Data[check+"-ready"] {
			return true
		}
		if id, ok := strings.CutPrefix(k, reviewPrefix); ok && cm.Namespace == "kube-system" && cm.Data[resultPrefix+id+"-ready"] == "" {
			return true
		}
	}
	return false
}

func observe(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, record *core.ConfigMap, tenant func(context.Context, string, string) error) error {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	api := kube.CoreV1().ConfigMaps(record.Namespace)
	var err error
	if record.DeletionTimestamp != nil {
		return nil
	}
	changed := false
	var result error
	checks := tenantChecks
	if record.Namespace == "kube-system" {
		changed, result = observeReviews(ctx, dc, record)
		checks = append([]string{"baseline", "jwks", "wizard", "tapr", "platform-owned", "market-lifecycle"}, frameworkChecks...)
	}
	for _, check := range checks {
		request := record.Data[check+"-request"]
		if request == "" || record.Data[check+"-ready"] == request {
			continue
		}
		parts := strings.Split(request, "/")
		if len(parts) != 4 || parts[0] == "" || parts[1] == "" || len(parts[3]) != 36 {
			continue
		}
		if epoch := rules.Version(); epoch != "" && !strings.HasSuffix(parts[0], ":"+epoch) {
			continue
		}
		var ok bool
		switch check {
		case "jwks":
			if parts[2] == "" {
				ok, err = JWKSIngressReady(ctx, kube)
			}
		case "baseline":
			if parts[2] != "" {
				continue
			}
			var pending string
			pending, err = Baseline(ctx, kube)
			ok = pending == ""
		case "platform-owned", "market-lifecycle", "framework-owned", "framework-api", "market-api", "market-receiver":
			ok, err = enrollmentReady(ctx, kube, dc, check, parts[2])
		case "tapr":
			if parts[2] != "" {
				continue
			}
			d, e := kube.AppsV1().Deployments("kube-system").Get(ctx, catalog.Owner, metav1.GetOptions{})
			if e != nil {
				result = errors.Join(result, e)
				continue
			}
			retired := d.Spec.Template.Annotations[catalog.TenantProxyAnnotation] == "retired"
			ok, err = TAPRReceiver(ctx, kube, retired)
			if ok && err == nil {
				ok, err = launcher.RoutesReady(ctx, dc, TAPRRoutes(retired))
			}
		case "wizard":
			if !catalog.WizardNamespace(parts[2]) {
				continue
			}
			ok, err = Wizard(ctx, kube, dc, parts[2])
		default:
			if parts[2] != record.Namespace {
				continue
			}
			if check == "app-list" || check == "tenant-workloads" {
				err = tenant(ctx, check, record.Namespace)
				ok = err == nil
			} else {
				ok, err = launcher.Ready(ctx, dc, check, record.Namespace)
			}
		}
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if ok {
			record.Data[check+"-ready"] = request
			changed = true
		}
	}
	if changed {
		if epoch := rules.Version(); epoch != "" {
			root, err := dc.Resource(platform.Resource).Get(ctx, platform.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			current, err := platform.CompiledEpoch(root)
			if err != nil || current != epoch {
				return fmt.Errorf("policy changed during observation")
			}
		}
		_, err = api.Update(ctx, record, metav1.UpdateOptions{})
		result = errors.Join(result, err)
	}
	return result
}
