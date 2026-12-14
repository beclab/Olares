package platform

import (
	"context"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/types"
	"os"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
)

const marker = "traffic.olares.io/platform-bootstrap"
const controller = "olares-traffic-policy-controller"

// Bootstrap binds the initial object to a durable install record. A missing
// policy after enrollment must never resurrect previously revoked defaults.
func Bootstrap(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) (*unstructured.Unstructured, error) {
	cms := kube.CoreV1().ConfigMaps("kube-system")
	cm, err := cms.Get(ctx, controller, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if cm.Labels["app.kubernetes.io/managed-by"] != controller || cm.DeletionTimestamp != nil {
		return nil, fmt.Errorf("unexpected platform bootstrap record")
	}
	claim := cm.Annotations[marker]
	if claim == "" {
		return nil, fmt.Errorf("missing platform bootstrap record")
	}
	if _, bundled := cm.Annotations[Pins]; bundled || os.Getenv(RequiredEnv) == "true" {
		return enroll(ctx, kube, dc, cm)
	}
	api := dc.Resource(Resource)
	o, err := api.Get(ctx, Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) && claim == "pending" {
		seed, err := Seed()
		if err != nil {
			return nil, err
		}
		if _, _, err = Compile(seed); err != nil {
			return nil, err
		}
		seed.SetAnnotations(map[string]string{"traffic.olares.io/bootstrap-uid": string(cm.UID)})
		o, err = api.Create(ctx, seed, meta.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			o, err = api.Get(ctx, Name, meta.GetOptions{})
		}
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if o.GetDeletionTimestamp() != nil || o.GetUID() == "" || o.GetAnnotations()["traffic.olares.io/bootstrap-uid"] != string(cm.UID) {
		return nil, fmt.Errorf("platform policy is not bound to this installation")
	}
	if claim != "pending" && claim != string(o.GetUID()) {
		return nil, fmt.Errorf("platform policy identity changed")
	}
	if claim == "pending" {
		cm.Annotations[marker] = string(o.GetUID())
		if _, err = cms.Update(ctx, cm, meta.UpdateOptions{}); err != nil {
			return nil, err
		}
	}
	return o, nil
}

type Store struct {
	installation types.UID
	dc           dynamic.Interface
	kube         kubernetes.Interface
	api          dynamic.ResourceInterface
	uid          string
	attempted    int64
	invalid      error
	generation   int64
	digest       string
}

// Open finishes initialization before any traffic writer is allowed to run.
func Open(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) (*Store, error) {
	o, err := Bootstrap(ctx, kube, dc)
	if err != nil {
		return nil, err
	}
	s := &Store{dc: dc, kube: kube, api: dc.Resource(Resource), uid: string(o.GetUID())}
	spec, _ := o.Object["spec"].(document)
	if _, ok := spec["services"]; ok {
		s.installation = types.UID(o.GetAnnotations()[Binding])
		if s.installation == "" {
			return nil, fmt.Errorf("missing installation identity")
		}
	} else if os.Getenv(RequiredEnv) == "true" {
		return nil, fmt.Errorf("single policy disabled")
	}
	if err = s.update(ctx, o); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) update(ctx context.Context, o *unstructured.Unstructured) error {
	if o.GetDeletionTimestamp() != nil || string(o.GetUID()) != s.uid {
		return fmt.Errorf("platform policy identity changed")
	}
	if g := o.GetGeneration(); s.attempted != g || s.attempted == 0 || s.installation != "" {
		var rev *rules.Revision
		var digest string
		var err error
		if s.installation != "" {
			cm, e := s.kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
			if e != nil {
				err = e
			} else if cm.UID != s.installation {
				err = fmt.Errorf("installation identity changed")
			} else {
				rev, digest, err = resolve(ctx, s.dc, cm, o)
			}
		} else {
			rev, digest, err = Compile(o)
		}

		s.invalid, s.attempted = err, g
		if err == nil && (s.generation != g || s.digest != digest) {
			rev.Activate()
			s.generation, s.digest = g, digest
		}
	}
	condition := meta.Condition{Type: "Compiled", Status: meta.ConditionTrue, Reason: "Compiled", ObservedGeneration: o.GetGeneration(), LastTransitionTime: meta.Now()}
	if s.invalid != nil {
		condition.Status, condition.Reason = meta.ConditionFalse, "InvalidConfiguration"
		condition.Message = "Cannot validate the selected traffic policy"
	}
	previous, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	if len(previous) == 1 {
		old, _ := previous[0].(map[string]any)
		if old["status"] == string(condition.Status) {
			if at, ok := old["lastTransitionTime"].(string); ok {
				if stamp, err := time.Parse(time.RFC3339, at); err == nil {
					condition.LastTransitionTime = meta.NewTime(stamp)
				}
			}
		}
	}
	entry := map[string]any{"type": condition.Type, "status": string(condition.Status), "reason": condition.Reason, "message": condition.Message, "observedGeneration": condition.ObservedGeneration, "lastTransitionTime": condition.LastTransitionTime.UTC().Format(time.RFC3339)}
	next := o.DeepCopy()
	status, _, _ := unstructured.NestedMap(next.Object, "status")
	if status == nil {
		status = map[string]any{}
	}
	if status["observedGeneration"] != o.GetGeneration() || s.invalid != nil || status["loadedDigest"] != s.digest {
		delete(status, "rules")
		delete(status, "httpSummary")
	}
	status["observedGeneration"], status["loadedGeneration"], status["loadedDigest"] = o.GetGeneration(), s.generation, s.digest
	status["conditions"] = []any{entry}
	if s.installation != "" {
		status["installationUID"] = string(s.installation)
		status["rootUID"] = s.uid
	}
	if !reflect.DeepEqual(o.Object["status"], status) {
		next.Object["status"] = status
		if _, err := s.api.UpdateStatus(ctx, next, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	return s.invalid
}

// Run observes a single named resource. Relisting after a watch timeout also
// recovers from compaction and missed events without reading release defaults.
func (s *Store) Run(ctx context.Context) error {
	opts := meta.ListOptions{FieldSelector: "metadata.name=" + Name}
	for ctx.Err() == nil {
		o, err := s.api.Get(ctx, Name, meta.GetOptions{})
		if err != nil && s.installation != "" {
			return fmt.Errorf("cannot verify platform identity: %w", err)
		}
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("initialized platform policy is missing: %w", err)
		}
		if err == nil {
			if string(o.GetUID()) != s.uid || o.GetDeletionTimestamp() != nil {
				return fmt.Errorf("initialized platform policy was replaced")
			}
			observed, _, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
			if s.installation != "" {
				if err = s.update(ctx, o); err != nil {
					if s.invalid != nil {
						return fmt.Errorf("selected version is no longer valid: %w", s.invalid)
					}
				} else if observed != s.attempted {
					continue
				} else if o.GetAnnotations()[Pending] != "" {
					if e := s.switchSelection(ctx, o, "Switch"); e != nil {
						klog.Warningf("pending traffic change: %v", e)
					} else {
						continue
					}
				}
				if err == nil {
					err = s.observe(ctx, o)
				}
			} else if o.GetGeneration() != s.attempted || observed != s.attempted {
				err = s.update(ctx, o)
			} else if s.invalid == nil {
				err = s.observe(ctx, o)
			}
		}
		if err == nil {
			timeout := int64(5)
			opts.TimeoutSeconds = &timeout
			opts.ResourceVersion = o.GetResourceVersion()
			w, watchErr := s.api.Watch(ctx, opts)
			if watchErr == nil {
				func() {
					defer w.Stop()
					for ev := range w.ResultChan() {
						item, ok := ev.Object.(*unstructured.Unstructured)
						if !ok || ev.Type == watch.Deleted || item.GetGeneration() != s.attempted || item.GetAnnotations()[Pending] != o.GetAnnotations()[Pending] {
							return
						}
					}
				}()
				continue
			}
			err = watchErr
		}
		if ctx.Err() == nil {
			klog.Warningf("platform policy reconciliation: %v", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	return nil
}

func (s *Store) observe(ctx context.Context, o *unstructured.Unstructured) error {
	if s.invalid != nil || s.generation != o.GetGeneration() || string(o.GetUID()) != s.uid || o.GetDeletionTimestamp() != nil {
		return fmt.Errorf("cannot observe stale traffic policy")
	}
	if s.installation != "" {
		if epoch, err := CompiledEpoch(o); err != nil || epoch != Epoch(o, s.digest) {
			return fmt.Errorf("cannot observe unverified selection")
		}
	}
	rows, err := HTTPStatus(ctx, s.dc, s.kube)
	if err != nil {
		return err
	}
	previous, found, err := unstructured.NestedSlice(o.Object, "status", "rules")
	if err != nil {
		return err
	}
	result, summary := summarizeHTTP(rows, s.generation, s.digest)
	current, _, err := unstructured.NestedMap(o.Object, "status", "httpSummary")
	if err != nil {
		return err
	}
	if found && reflect.DeepEqual(previous, result) && reflect.DeepEqual(current, summary) {
		return nil
	}
	next := o.DeepCopy()
	if err := unstructured.SetNestedSlice(next.Object, result, "status", "rules"); err != nil {
		return err
	}
	if err := unstructured.SetNestedMap(next.Object, summary, "status", "httpSummary"); err != nil {
		return err
	}
	_, err = s.api.UpdateStatus(ctx, next, meta.UpdateOptions{})
	return err
}

// Read loads the controller-compiled generation before a CLI handoff compares
// an installed workload against the platform's desired policy.
func Read(ctx context.Context, cfg *rest.Config) error {
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	o, err := dc.Resource(Resource).Get(ctx, Name, meta.GetOptions{})
	if err != nil {
		return err
	}
	var rev *rules.Revision
	var digest string
	if _, ok, _ := unstructured.NestedSlice(o.Object, "spec", "services"); ok {
		kube, e := kubernetes.NewForConfig(cfg)
		if e != nil {
			return e
		}
		cm, e := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
		if e != nil {
			return e
		}
		rev, digest, err = resolve(ctx, dc, cm, o)
		if err == nil {
			_, err = CompiledEpoch(o)
		}
	} else {
		if os.Getenv(RequiredEnv) == "true" {
			return fmt.Errorf("single policy disabled")
		}
		rev, digest, err = Compile(o)
	}
	if err != nil {
		return err
	}
	loaded, _, _ := unstructured.NestedInt64(o.Object, "status", "loadedGeneration")
	recorded, _, _ := unstructured.NestedString(o.Object, "status", "loadedDigest")
	if o.GetDeletionTimestamp() != nil || o.GetUID() == "" || loaded != o.GetGeneration() || recorded != digest {
		return fmt.Errorf("platform policy generation %d is pending", o.GetGeneration())
	}
	rev.Activate()
	return nil
}
