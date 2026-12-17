package projection

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"

	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	networking "k8s.io/client-go/kubernetes/typed/networking/v1"
)

// Preserve existing platform dependencies only for unmeshed receivers.
// A legacy all-Pod selector must not open the backend beside the proxy.
func platformIngress(namespace, name string) bool {
	if namespace == "os-framework" {
		return slices.Contains([]string{"os-system-np", "files-np", "system-provider-np", "system-middleware-np", "opentelemetry-collector-np"}, name)
	}
	return strings.HasPrefix(namespace, "user-space-") && name == "user-space-np"
}

// Reconcile makes at most one conditional mutation per snapshot. A false
// result requires another read. A true result denotes API convergence only.
func (h Handoff) Reconcile(ctx context.Context, s Store, want []net.NetworkPolicy) (bool, error) {
	baseline, err := Baseline(h.Name)
	if err != nil || h.UID == "" || h.Release == "" || !h.Exclusive || h.Digest != Digest(want) {
		return false, fmt.Errorf("unauthorized policy inventory")
	}
	desired := map[string]net.NetworkPolicy{}
	for _, p := range want {
		if p.Namespace != h.Name || p.Name == "" || p.UID != "" || p.ResourceVersion != "" || !access.IngressOnly(p.Spec) {
			return false, fmt.Errorf("invalid desired policy")
		}
		if _, ok := desired[p.Name]; ok {
			return false, fmt.Errorf("duplicate desired policy")
		}
		desired[p.Name] = p
	}
	if !equality.Semantic.DeepEqual(desired[baseline.Name].Spec, baseline.Spec) {
		return false, fmt.Errorf("missing isolation baseline")
	}
	if err := h.verify(ctx, s); err != nil {
		return false, err
	}
	list, err := s.List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, err
	}
	if list == nil || list.Continue != "" || list.ResourceVersion == "" {
		return false, fmt.Errorf("incomplete network policy list")
	}
	current := map[string]net.NetworkPolicy{}
	for _, p := range list.Items {
		if p.Namespace != h.Name || p.UID == "" || p.ResourceVersion == "" || p.DeletionTimestamp != nil {
			return false, fmt.Errorf("unstable policy inventory")
		}
		// Leave independent outbound policy intact. Mixed policies must be
		// split before handoff; replacing one would change outbound access.
		if !access.IngressOnly(p.Spec) {
			_, collision := desired[p.Name]
			if !collision && len(p.Spec.PolicyTypes) == 1 && p.Spec.PolicyTypes[0] == net.PolicyTypeEgress && len(p.Spec.Ingress) == 0 {
				continue
			}
			return false, fmt.Errorf("cannot take over non-ingress policy %s/%s", h.Name, p.Name)
		}
		if platformIngress(h.Name, p.Name) {
			legacy := p.DeepCopy()
			selector := &legacy.Spec.PodSelector
			exclude := baseline.Spec.PodSelector.MatchExpressions[0]
			if !slices.ContainsFunc(selector.MatchExpressions, func(v metav1.LabelSelectorRequirement) bool { return equality.Semantic.DeepEqual(v, exclude) }) {
				selector.MatchExpressions = append(selector.MatchExpressions, exclude)
			}
			desired[p.Name] = *legacy
		}
		current[p.Name] = p
	}
	if err := h.verify(ctx, s); err != nil {
		return false, err
	}
	keys := slices.Sorted(maps.Keys(desired))
	keys = append([]string{baseline.Name}, slices.DeleteFunc(keys, func(k string) bool { return k == baseline.Name })...)
	for _, name := range keys {
		p := desired[name]
		existing, ok := current[name]
		if !ok {
			_, err := s.Create(ctx, &p, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
			return false, err
		}
		if len(existing.OwnerReferences) > 0 || len(existing.Finalizers) > 0 {
			return false, fmt.Errorf("policy still controlled by another writer")
		}
		if !equality.Semantic.DeepEqual(existing.Spec, p.Spec) {
			existing.Spec = p.Spec
			_, err := s.Update(ctx, &existing, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
			return false, err
		}
		delete(current, name)
	}
	if len(current) == 0 {
		return true, nil
	}
	// Never use labels as an ownership exemption. Re-read the namespace
	// immediately before deletion and let the API reject concurrent changes.
	extra := current[slices.Min(slices.Collect(maps.Keys(current)))]
	if err := h.verify(ctx, s); err != nil {
		return false, err
	}
	return false, s.Delete(ctx, extra.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &extra.UID, ResourceVersion: &extra.ResourceVersion}})
}

// Store is scoped to one namespace by the caller. A failed or partial
// listing must never be treated as an empty namespace.
type Store interface {
	Namespace(context.Context) (*core.Namespace, error)
	List(context.Context, metav1.ListOptions) (*net.NetworkPolicyList, error)
	Create(context.Context, *net.NetworkPolicy, metav1.CreateOptions) (*net.NetworkPolicy, error)
	Update(context.Context, *net.NetworkPolicy, metav1.UpdateOptions) (*net.NetworkPolicy, error)
	Delete(context.Context, string, metav1.DeleteOptions) error
}

type legacyStore struct {
	networking.NetworkPolicyInterface
	namespaceStore
}
