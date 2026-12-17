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
	return checkPolicy(ctx, r, meshIngress(ns), namespaceUID, installation)
}

func checkPolicy(ctx context.Context, r access.Registry, want net.NetworkPolicy, namespaceUID, installation types.UID) error {
	ns := want.Namespace
	p, err := r.Client.NetworkingV1().NetworkPolicies(ns).Get(ctx, want.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if namespaceUID == "" || installation == "" || p.UID == "" || p.DeletionTimestamp != nil ||
		p.Labels["app.kubernetes.io/managed-by"] != access.Executor ||
		p.Labels["access.olares.io/network-uid"] != string(namespaceUID) ||
		p.Annotations["access.olares.io/network-installation"] != string(installation) ||
		len(p.OwnerReferences)+len(p.Finalizers) != 0 || !equality.Semantic.DeepEqual(p.Spec, want.Spec) {
		return fmt.Errorf("mesh transport not ready in %s", ns)
	}
	return nil
}
