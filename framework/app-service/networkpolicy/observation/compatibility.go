package observation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// Review checks the inventory saved by an older installer. It returns only a
// decision. Callers cannot supply an API group, resource URL, or write operation.
type Review struct {
	Check                                                    string                      `json:"check"`
	Namespace, Record, Name, Kind, Release, ReleaseNamespace string                      `json:",omitempty"`
	Routes                                                   []launcher.Route            `json:",omitempty"`
	Objects                                                  []unstructured.Unstructured `json:",omitempty"`
	Route, Server                                            string                      `json:",omitempty"`
	Transport                                                bool                        `json:",omitempty"`
	Tracked                                                  bool                        `json:",omitempty"`
}

type envelope struct {
	Expires time.Time
	Review  Review
}

const reviewPrefix = "review-"
const resultPrefix = "result-"

type ReviewFunc func(context.Context, Review) (string, error)

func Reviewer(kube kubernetes.Interface) ReviewFunc {
	return func(ctx context.Context, r Review) (string, error) { return Decide(ctx, kube, r) }
}

// Decide exchanges a one-use challenge in the bootstrap record. Independent
// requests patch disjoint keys. Old decisions cannot release a different check.
func Decide(ctx context.Context, kube kubernetes.Interface, r Review) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	until, _ := ctx.Deadline()
	payload, err := json.Marshal(envelope{until.UTC(), r})
	if err != nil {
		return "", err
	}
	id := string(uuid.NewUUID())
	key, reply := reviewPrefix+id, resultPrefix+id+"-ready"
	binding := fmt.Sprintf("%x/", sha256.Sum256(payload))
	api := kube.CoreV1().ConfigMaps("kube-system")
	patch := func(ctx context.Context, value any) error {
		body, err := json.Marshal(map[string]any{"data": map[string]any{key: value}})
		if err != nil {
			return err
		}
		_, err = api.Patch(ctx, catalog.Owner, types.MergePatchType, body, meta.PatchOptions{})
		return err
	}
	if err := patch(ctx, string(payload)); err != nil {
		return "", err
	}
	defer func() {
		clean, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		_ = patch(clean, nil)
	}()
	var decision string
	err = wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		cm, err := api.Get(ctx, catalog.Owner, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		if cm.Data[key] != string(payload) {
			return false, fmt.Errorf("compatibility review changed")
		}
		result, ok := strings.CutPrefix(cm.Data[reply], binding)
		if ok {
			decision = result
		}
		return ok, nil
	})
	if err != nil {
		return "", fmt.Errorf("wait for controller compatibility check %s: %w", r.Check, err)
	}
	if decision == "conflict" {
		return "", fmt.Errorf("existing policy conflicts with the %s contract", r.Check)
	}
	return decision, nil
}

// Only the fixed kube-system record can request historical release checks.
func observeReviews(ctx context.Context, dc dynamic.Interface, cm *core.ConfigMap) (changed bool, failures error) {
	for key, raw := range cm.Data {
		if id, ok := strings.CutPrefix(key, resultPrefix); ok && strings.HasSuffix(id, "-ready") {
			if _, exists := cm.Data[reviewPrefix+strings.TrimSuffix(id, "-ready")]; !exists {
				delete(cm.Data, key)
				changed = true
			}
			continue
		}
		id, ok := strings.CutPrefix(key, reviewPrefix)
		if !ok || len(id) != 36 {
			continue
		}
		var e envelope
		if err := json.Unmarshal([]byte(raw), &e); err != nil || !e.Expires.After(time.Now()) || time.Until(e.Expires) > 3*time.Minute {
			delete(cm.Data, key)
			changed = true
			continue
		}
		reply := resultPrefix + id + "-ready"
		binding := fmt.Sprintf("%x/", sha256.Sum256([]byte(raw)))
		if strings.HasPrefix(cm.Data[reply], binding) {
			continue
		}
		decision, err := e.Review.Evaluate(ctx, dc)
		if err != nil && !apierrors.IsNotFound(err) {
			failures = errors.Join(failures, fmt.Errorf("check %s: %w", e.Review.Check, err))
		}
		if err == nil && decision != "" {
			cm.Data[reply] = binding + decision
			changed = true
		}
	}
	return changed, failures
}

func (r Review) Evaluate(ctx context.Context, dc dynamic.Interface) (string, error) {
	ready := func(ok bool, err error) (string, error) {
		if err != nil || !ok {
			return "", err
		}
		return "ready", nil
	}
	switch r.Check {
	case "framework":
		return ready(FrameworkPolicies(ctx, dc, r.Objects, r.Route, r.Server, r.Transport))
	case "server":
		err := CheckAppServiceServer(ctx, dc)
		return ready(err == nil, err)
	case "prepared":
		if err := CheckAppServiceServer(ctx, dc); err != nil {
			return "", err
		}
		for _, route := range r.Routes {
			if route.Namespace != fm.Namespace || route.Server != "app-service-api" || len(validation.IsDNS1123Label(route.Name)) != 0 {
				return "conflict", nil
			}
			for _, kind := range []string{"MeshTLSAuthentication", "AuthorizationPolicy"} {
				gvr, _ := fm.Resource(kind)
				obj, err := dc.Resource(gvr).Namespace(fm.Namespace).Get(ctx, route.Name, meta.GetOptions{})
				if err != nil {
					return "", err
				}
				if obj.GetDeletionTimestamp() != nil {
					return "", nil
				}
			}
		}
		return ready(launcher.RoutesReady(ctx, dc, r.Routes))
	case "auth-before-handoff":
		if len(r.Objects) == 0 {
			return "conflict", nil
		}
		for _, want := range r.Objects {
			gvr, err := fm.Resource(want.GetKind())
			if err != nil || want.GetNamespace() != fm.Namespace {
				return "conflict", nil
			}
			o, err := dc.Resource(gvr).Namespace(fm.Namespace).Get(ctx, want.GetName(), meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				return "conflict", nil
			}
			if err != nil {
				return "", err
			}
			if o.GetDeletionTimestamp() != nil || len(o.GetOwnerReferences()) != 0 || o.GetLabels()[catalog.OwnerLabel] != "Helm" ||
				o.GetAnnotations()["meta.helm.sh/release-name"] != fm.Namespace || o.GetAnnotations()["meta.helm.sh/release-namespace"] != fm.Namespace ||
				!reflect.DeepEqual(o.Object["spec"], want.Object["spec"]) {
				return "conflict", nil
			}
		}
		return "ready", nil
	case "handoff":
		if !(r.Namespace == fm.Namespace && (r.Record == fm.FrameworkRecord || r.Record == "auth-backend") || r.Namespace == "os-platform" && r.Record == fm.PlatformRecord) {
			return "conflict", nil
		}
		for _, o := range r.Objects {
			if _, err := fm.Resource(o.GetKind()); err != nil || o.GetNamespace() != r.Namespace {
				return "conflict", nil
			}
		}
		return ready(OwnedPolicies(ctx, dc, r.Namespace, r.Record, r.Objects))
	case "legacy-vault":
		if !catalog.WizardNamespace("user-space-" + r.Name) {
			return "conflict", nil
		}
		gvr, _ := fm.Resource("AuthorizationPolicy")
		_, err := dc.Resource(gvr).Namespace(fm.Namespace).Get(ctx, "vault-rpc-"+r.Name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			if status, ok := err.(apierrors.APIStatus); ok && status.Status().Details != nil && status.Status().Details.Name == "vault-rpc-"+r.Name {
				return "missing", nil
			}
		}
		return ready(err == nil, err)
	case "helm-handoff":
		return r.helmHandoff(ctx, dc)
	}
	return "conflict", nil
}

func (r Review) helmHandoff(ctx context.Context, dc dynamic.Interface) (string, error) {
	gvr, err := fm.Resource(r.Kind)
	if err != nil || len(validation.IsDNS1123Label(r.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(r.Name)) != 0 {
		return "conflict", nil
	}
	o, err := dc.Resource(gvr).Namespace(r.Namespace).Get(ctx, r.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	labels, ann := o.GetLabels(), o.GetAnnotations()
	if o.GetDeletionTimestamp() != nil {
		return "conflict", nil
	}
	adopted := labels[catalog.OwnerLabel] == catalog.Owner && (labels[fm.MigratedLabel] == fm.FrameworkRecord || labels[fm.MigratedLabel] == "auth-backend") && r.Namespace == fm.Namespace && r.Release == fm.Namespace && r.ReleaseNamespace == fm.Namespace && len(o.GetOwnerReferences()) == 0 && ann["helm.sh/resource-policy"] == "keep"
	if len(r.Objects) == 0 {
		if adopted {
			return "handoff", nil
		}
		if labels[catalog.OwnerLabel] == "Helm" && ann["meta.helm.sh/release-name"] == r.Release && ann["meta.helm.sh/release-namespace"] == r.ReleaseNamespace {
			return "owned", nil
		}
		return "conflict", nil
	}
	if len(r.Objects) != 1 {
		return "conflict", nil
	}
	want := r.Objects[0].Object["spec"]
	if labels[catalog.OwnerLabel] == catalog.Owner && (!r.Tracked || adopted) && reflect.DeepEqual(want, o.Object["spec"]) {
		return "handoff", nil
	}
	return "conflict", nil
}
