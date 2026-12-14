package platform

import (
	"context"
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/types"
	"reflect"
	"time"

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
	return enroll(ctx, kube, dc, cm)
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
	s.installation = types.UID(o.GetAnnotations()[Binding])
	if s.installation == "" {
		return nil, fmt.Errorf("missing installation identity")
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
	g := o.GetGeneration()
	var rev *rules.Revision
	var digest string
	cm, err := s.kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
	if err == nil {
		if cm.UID != s.installation {
			err = fmt.Errorf("installation identity changed")
		} else {
			rev, digest, err = resolve(ctx, s.dc, cm, o)
		}
	}
	s.invalid, s.attempted = err, g
	if err == nil && (s.generation != g || s.digest != digest) {
		rev.Activate()
		s.generation, s.digest = g, digest
	}
	status := CompilationStatus(o, s.generation, s.digest, s.invalid)
	next := o.DeepCopy()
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
		if err != nil {
			return fmt.Errorf("cannot verify platform identity: %w", err)
		}
		if string(o.GetUID()) != s.uid || o.GetDeletionTimestamp() != nil {
			return fmt.Errorf("initialized platform policy was replaced")
		}
		observed, _, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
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
	if epoch, err := CompiledEpoch(o); err != nil || epoch != Epoch(o, s.digest) {
		return fmt.Errorf("cannot observe unverified selection")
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
	if _, ok, _ := unstructured.NestedSlice(o.Object, "spec", "services"); !ok {
		return fmt.Errorf("single policy disabled")
	}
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

// CompilationStatus reports only the last successfully loaded revision and
// invalidates observations whenever the proposed generation changes.
func CompilationStatus(o *unstructured.Unstructured, generation int64, digest string, compileErr error) document {
	condition := meta.Condition{Type: "Compiled", Status: meta.ConditionTrue, Reason: "Compiled", ObservedGeneration: o.GetGeneration(), LastTransitionTime: meta.Now()}
	if compileErr != nil {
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
	status, _, _ := unstructured.NestedMap(o.Object, "status")
	if status == nil {
		status = map[string]any{}
	}
	if status["observedGeneration"] != o.GetGeneration() || compileErr != nil || status["loadedDigest"] != digest {
		delete(status, "rules")
		delete(status, "httpSummary")
	}
	status["observedGeneration"], status["loadedGeneration"], status["loadedDigest"] = o.GetGeneration(), generation, digest
	status["conditions"] = []any{entry}
	status["installationUID"] = o.GetAnnotations()[Binding]
	status["rootUID"] = string(o.GetUID())

	return status
}
