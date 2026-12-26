package projection

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

type namespaceStore struct {
	client kubernetes.Interface
	name   string
}

func (s namespaceStore) Namespace(ctx context.Context) (*core.Namespace, error) {
	return s.client.CoreV1().Namespaces().Get(ctx, s.name, metav1.GetOptions{})
}

// Handoff is a verified installation record, never inferred from labels.
// The digest covers all dependencies, baselines and active contributions.
type Handoff struct {
	Name            string
	UID             types.UID
	Release, Digest string
	Exclusive       bool
}

func Digest(policies []net.NetworkPolicy) string {
	ordered := slices.Clone(policies)
	slices.SortFunc(ordered, func(a, b net.NetworkPolicy) int { return strings.Compare(a.Name, b.Name) })
	return objectName("np", ordered)
}

func (h Handoff) verify(ctx context.Context, s interface {
	Namespace(context.Context) (*core.Namespace, error)
}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ns, err := s.Namespace(ctx)
	if err != nil {
		return err
	}
	if ns == nil || ns.Name != h.Name || ns.UID != h.UID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
		return fmt.Errorf("namespace no longer active or handed over")
	}
	return nil
}

// CheckTransport verifies the native writer's readback. The mesh projector
// never prunes or competes with Helm or the bootstrap NetworkPolicy writer.
func CheckTransport(ctx context.Context, r access.Registry, ns string, namespaceUID, installation types.UID) error {
	list, err := r.Client.NetworkingV1().NetworkPolicies(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	return ValidateTransport(list, ns, namespaceUID, installation)
}

func transports(ns string) ([]net.NetworkPolicy, error) {
	if ns == "os-protected" {
		return network.ProtectedIngress()
	}
	return []net.NetworkPolicy{meshIngress(ns)}, nil
}

func accessNetwork(ns string) ([]net.NetworkPolicy, error) {
	policies, err := transports(ns)
	if err != nil {
		return nil, err
	}
	base, err := Baseline(ns)
	if err != nil {
		return nil, err
	}
	return append(policies, base), nil
}

// ValidateTransport checks every additive ingress policy, including unmanaged ones.
func ValidateTransport(list *net.NetworkPolicyList, ns string, namespaceUID, installation types.UID) error {
	if list == nil || list.Continue != "" {
		return fmt.Errorf("incomplete policy inventory in %s", ns)
	}
	want, err := transports(ns)
	if err != nil {
		return err
	}
	pending := map[string]net.NetworkPolicySpec{}
	for _, p := range want {
		pending[p.Name] = p.Spec
	}
	for i := range list.Items {
		p := &list.Items[i]
		if spec, ok := pending[p.Name]; ok {
			if p.Namespace != ns || !ownedPolicy(p, namespaceUID, installation) || (!equality.Semantic.DeepEqual(p.Spec, spec) && !network.RestrictedEntrance(p, spec)) {
				return fmt.Errorf("unverified transport %s/%s", ns, p.Name)
			}
			delete(pending, p.Name)
			continue
		}
		if len(p.Spec.Ingress) == 0 || excludesMesh(p.Spec.PodSelector) {
			continue
		}
		if !ownedPolicy(p, namespaceUID, installation) || !network.MatchesTransportException(p) {
			return fmt.Errorf("overlapping mesh ingress %s/%s", ns, p.Name)
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("mesh-inbound transport not ready in %s", ns)
	}
	return nil
}

func excludesMesh(selector metav1.LabelSelector) bool {
	for _, expr := range selector.MatchExpressions {
		if expr.Key == meshLabel && expr.Operator == metav1.LabelSelectorOpNotIn && slices.Contains(expr.Values, "os-mesh") {
			return true
		}
	}
	return false
}

func ownedPolicy(p *net.NetworkPolicy, namespaceUID, installation types.UID) bool {
	return namespaceUID != "" && installation != "" && p.UID != "" && p.DeletionTimestamp == nil &&
		p.Labels["app.kubernetes.io/managed-by"] == access.Executor &&
		p.Labels["access.olares.io/network-uid"] == string(namespaceUID) &&
		p.Annotations["access.olares.io/network-installation"] == string(installation) &&
		len(p.OwnerReferences)+len(p.Finalizers) == 0
}

func checkPolicy(ctx context.Context, r access.Registry, want net.NetworkPolicy, namespaceUID, installation types.UID) error {
	ns := want.Namespace
	p, err := r.Client.NetworkingV1().NetworkPolicies(ns).Get(ctx, want.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !ownedPolicy(p, namespaceUID, installation) || !equality.Semantic.DeepEqual(p.Spec, want.Spec) {
		return fmt.Errorf("mesh transport not ready in %s", ns)
	}
	return nil
}
