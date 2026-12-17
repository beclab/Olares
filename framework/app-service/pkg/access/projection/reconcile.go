package projection

import (
	"context"
	"fmt"

	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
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
	if list.Continue != "" {
		return fmt.Errorf("incomplete policy inventory in %s", ns)
	}
	want := meshIngress(ns)
	found := false
	for i := range list.Items {
		p := &list.Items[i]
		if p.Name == want.Name {
			found = ownedPolicy(p, namespaceUID, installation) && equality.Semantic.DeepEqual(p.Spec, want.Spec)
			continue
		}
		if len(p.Spec.Ingress) == 0 || excludesMesh(p.Spec.PodSelector) {
			continue
		}
		if !ownedPolicy(p, namespaceUID, installation) || !transportException(p) {
			return fmt.Errorf("overlapping mesh ingress %s/%s", ns, p.Name)
		}
	}
	if !found {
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

// Only the controller can own exceptions. The installation also checks the
// exact L4 peer inventory, and the network writer verifies the named JWKS port.
func transportException(p *net.NetworkPolicy) bool {
	if !access.IngressOnly(p.Spec) || len(p.Spec.Ingress) != 1 || len(p.Spec.Ingress[0].From) == 0 {
		return false
	}
	ports := p.Spec.Ingress[0].Ports
	switch p.Namespace + "/" + p.Name {
	case "os-gateway/entry-l4":
		return equality.Semantic.DeepEqual(ports, append(transportPorts(8443), transportPorts(9444)...))
	case "os-framework/files-np":
		return p.Spec.PodSelector.MatchLabels["app"] == "files" && equality.Semantic.DeepEqual(ports, transportPorts(445))
	case "os-framework/allow-app-gateway-caller-jwt-jwks":
		if p.Spec.PodSelector.MatchLabels["tier"] != "app-service" || len(ports) != 1 || ports[0].Port == nil {
			return false
		}
		port := ports[0].Port.IntVal
		return port > 0 && port != 6755 && port != 4143 && equality.Semantic.DeepEqual(ports, transportPorts(port))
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
