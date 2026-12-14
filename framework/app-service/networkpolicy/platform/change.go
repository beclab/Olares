package platform

import (
	"context"
	"fmt"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	Publisher     = "traffic.olares.io/publisher"
	Reviewer      = "traffic.olares.io/reviewer"
	Pending       = "traffic.olares.io/request"
	AppliedChange = "traffic.olares.io/decision"
	DecisionUID   = "traffic.olares.io/decision-uid"
)

func str(m document, k string) string { s, _ := m[k].(string); return s }

// A change is one immutable request. Only the admission-checked reviewer
// may add the decision. Expiration applies to submission, not to restarts.
func decision(ctx context.Context, dc dynamic.Interface, o *unstructured.Unstructured, name string, commit bool) (*unstructured.Unstructured, error) {
	if len(validation.IsDNS1123Label(name)) != 0 {
		return nil, fmt.Errorf("invalid change reference")
	}
	change, err := dc.Resource(ChangeResource).Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	spec, _ := change.Object["spec"].(document)
	requester := str(spec, "requester")
	reviewer := change.GetAnnotations()[Reviewer]
	next, _ := spec["selection"].(document)
	digest, err := bundle.RootDigest(next)
	if err != nil {
		return nil, err
	}
	current, _ := o.Object["spec"].(document)
	before, err := bundle.RootDigest(current)
	if err != nil {
		return nil, err
	}
	gen := o.GetGeneration()
	if !commit {
		gen--
	}
	if change.GetDeletionTimestamp() != nil || change.GetUID() == "" || len(change.GetOwnerReferences()) != 0 || change.GetGeneration() != 1 ||
		spec["installation"] != o.GetAnnotations()[Binding] || spec["root"] != string(o.GetUID()) || spec["generation"] != gen ||
		(spec["action"] != "Switch" && spec["action"] != "Repair") || spec["digest"] != digest || spec["previous"] == digest || requester == "" || reviewer == "" || requester == reviewer {
		return nil, fmt.Errorf("unapproved change or stale identity")
	}
	if commit {
		stamp := change.GetCreationTimestamp()
		if spec["previous"] != before || stamp.IsZero() || time.Since(stamp.Time) > 15*time.Minute || time.Since(stamp.Time) < -time.Minute {
			return nil, fmt.Errorf("expired change or stale predecessor")
		}
	} else if before != digest || o.GetAnnotations()[DecisionUID] != string(change.GetUID()) {
		return nil, fmt.Errorf("selection no longer matches approval")
	}
	return change, nil
}

func approvedDigest(ctx context.Context, dc dynamic.Interface, o *unstructured.Unstructured) (string, error) {
	change, err := decision(ctx, dc, o, o.GetAnnotations()[AppliedChange], false)
	if err != nil {
		return "", err
	}
	return str(change.Object["spec"].(document), "digest"), nil
}

type preview struct {
	liveReader
	current, proposed   *unstructured.Unstructured
	requester, reviewer string
}

func (p preview) Root(ctx context.Context) (*unstructured.Unstructured, error) {
	live, err := p.liveReader.Root(ctx)
	if err != nil {
		return nil, err
	}
	if live.GetUID() != p.current.GetUID() || live.GetResourceVersion() != p.current.GetResourceVersion() || live.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("selection changed during preview")
	}
	return p.proposed, nil
}
func objectSpec(o *unstructured.Unstructured) document {
	spec, _ := o.Object["spec"].(document)
	return spec
}

func (p preview) Service(ctx context.Context, name string) (*unstructured.Unstructured, error) {
	o, err := p.liveReader.Service(ctx, name)
	if err != nil {
		return nil, err
	}
	actor := o.GetAnnotations()[Publisher]
	if (actor == "" && name != str(objectSpec(o), "service")+"-v1") || actor == p.reviewer || actor == p.requester || len(o.GetOwnerReferences()) != 0 || o.GetGeneration() != 1 {
		return nil, fmt.Errorf("receiver publisher cannot review or submit a change")
	}
	return o, nil
}

// Invalid proposals have no effect on a healthy selection. The single root
// update uses resourceVersion as a compare-and-swap against the preview.
func (s *Store) switchSelection(ctx context.Context, o *unstructured.Unstructured, action string) error {
	id := o.GetAnnotations()[Pending]
	if id == "" {
		return nil
	}
	change, err := decision(ctx, s.dc, o, id, true)
	if err != nil {
		return err
	}
	spec := change.Object["spec"].(document)
	if spec["action"] != action {
		return fmt.Errorf("change is not authorized for %s", action)
	}
	next := o.DeepCopy()
	next.Object["spec"] = spec["selection"]
	a := next.GetAnnotations()
	delete(a, Pending)
	a[AppliedChange] = id
	a[DecisionUID] = string(change.GetUID())
	next.SetAnnotations(a)
	names, err := selectedNames(objectSpec(next))
	if err != nil {
		return err
	}
	v := bundle.Version{Installation: s.installation, Root: o.GetUID(), Generation: o.GetGeneration(), Digest: str(spec, "digest")}
	snap, err := bundle.Resolve(ctx, preview{liveReader{s.dc}, o, next, str(spec, "requester"), change.GetAnnotations()[Reviewer]}, bundle.Selection{Version: v, Services: names})
	if err != nil {
		return err
	}
	cm, err := s.kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
	if err != nil {
		return err
	}
	if cm.UID != s.installation {
		return fmt.Errorf("installation identity changed")
	}
	if err = checkRecord(cm, o); err != nil {
		return err
	}
	limits, err := installedBaseline(cm)
	if err != nil {
		return err
	}
	if _, err = limits.compileServices(names, snap.Service); err != nil {
		return err
	}
	confirmed, err := decision(ctx, s.dc, o, id, true)
	if err != nil {
		return err
	}
	if confirmed.GetUID() != change.GetUID() || confirmed.GetResourceVersion() != change.GetResourceVersion() {
		return fmt.Errorf("decision changed during preflight")
	}
	_, err = s.api.Update(ctx, next, meta.UpdateOptions{})
	return err
}

// RepairSelection runs after the withdrawal barrier. It can replace an
// invalid selection on the original root, never recreate the installation,
// adopt a new UID, or silently reinstate a previous grant.
func RepairSelection(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) error {
	o, err := (liveReader{dc}).Root(ctx)
	if err != nil {
		return err
	}
	if o.GetAnnotations()[Pending] == "" {
		return nil
	}
	cm, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, controller, meta.GetOptions{})
	if err != nil {
		return err
	}
	if err = checkRecord(cm, o); err != nil {
		return err
	}
	if _, _, err = resolve(ctx, dc, cm, o); err == nil {
		return nil
	}
	conditions, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	if len(conditions) != 1 {
		return fmt.Errorf("repair requires a failed compilation receipt")
	}
	c, _ := conditions[0].(document)
	if c["type"] != "Compiled" || c["status"] != "False" || c["observedGeneration"] != o.GetGeneration() {
		return fmt.Errorf("selection has no current failure receipt")
	}
	s := Store{kube: kube, dc: dc, api: dc.Resource(Resource), installation: cm.UID}
	return s.switchSelection(ctx, o, "Repair")
}
