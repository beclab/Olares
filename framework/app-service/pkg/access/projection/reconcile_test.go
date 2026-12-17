package projection

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type memoryStore struct {
	ns                       core.Namespace
	list                     net.NetworkPolicyList
	reads, writes, replaceAt int
	readErr, writeErr        error
}

func (s *memoryStore) Namespace(context.Context) (*core.Namespace, error) {
	s.reads++
	if s.reads == s.replaceAt {
		s.ns.UID = "replaced"
	}
	return &s.ns, nil
}
func (s *memoryStore) List(context.Context, metav1.ListOptions) (*net.NetworkPolicyList, error) {
	return s.list.DeepCopy(), s.readErr
}
func (s *memoryStore) Create(_ context.Context, p *net.NetworkPolicy, _ metav1.CreateOptions) (*net.NetworkPolicy, error) {
	s.writes++
	if s.writeErr != nil {
		return nil, s.writeErr
	}
	p.UID = "object"
	p.ResourceVersion = "1"
	s.list.Items = append(s.list.Items, *p)
	return p, nil
}
func (s *memoryStore) Update(_ context.Context, p *net.NetworkPolicy, _ metav1.UpdateOptions) (*net.NetworkPolicy, error) {
	s.writes++
	if s.writeErr != nil {
		return nil, s.writeErr
	}
	for i, old := range s.list.Items {
		if old.Name == p.Name && old.UID == p.UID && old.ResourceVersion == p.ResourceVersion {
			s.list.Items[i] = *p
			return p, nil
		}
	}
	return nil, errors.New("conflict")
}
func inventory(t *testing.T) (Handoff, *memoryStore, []net.NetworkPolicy) {
	t.Helper()
	base, err := Baseline("tenant")
	require.NoError(t, err)
	want := []net.NetworkPolicy{base}
	s := new(memoryStore)
	s.ns.Name, s.ns.UID, s.ns.Status.Phase = "tenant", "uid", core.NamespaceActive
	s.list.ResourceVersion = "42"
	return Handoff{Name: "tenant", UID: "uid", Release: "v1", Digest: Digest(want), Exclusive: true}, s, want
}
func TestReconcileRepairAndRetry(t *testing.T) {
	h, s, want := inventory(t)
	run := func(stable bool) {
		t.Helper()
		got, err := h.Reconcile(t.Context(), s, want)
		require.NoError(t, err)
		require.Equal(t, stable, got)
	}
	run(false)
	run(true)
	run(true)
	require.Equal(t, 1, s.writes)
	s.list.Items[0].Spec.Ingress = nil
	s.writeErr = errors.New("conflict")
	_, err := h.Reconcile(t.Context(), s, want)
	require.ErrorIs(t, err, s.writeErr)
	s.writeErr = nil
	run(false)
	run(true)
	require.Equal(t, 3, s.writes)
	require.Equal(t, want[0].Spec, s.list.Items[0].Spec)
}
func TestRefuseChangesToOutboundPolicy(t *testing.T) {
	for _, mode := range []string{"mixed", "name collision", "desired egress"} {
		t.Run(mode, func(t *testing.T) {
			h, s, want := inventory(t)
			p := networkPolicy(h.Name, "outbound")
			p.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeEgress}
			switch mode {
			case "mixed":
				p.Spec.PolicyTypes = append(p.Spec.PolicyTypes, net.PolicyTypeIngress)
			case "name collision":
				p.Name = want[0].Name
			case "desired egress":
				want = append(want, p)
				h.Digest = Digest(want)
			}
			if mode != "desired egress" {
				p.UID, p.ResourceVersion = "outbound", "37"
				s.list.Items = []net.NetworkPolicy{p}
			}
			stable, err := h.Reconcile(t.Context(), s, want)
			require.Error(t, err)
			require.False(t, stable)
			require.Zero(t, s.writes)
		})
	}
}

func TestBlockedInventory(t *testing.T) {
	for _, change := range []func(*Handoff, *memoryStore){
		func(h *Handoff, s *memoryStore) { h.Exclusive = false },
		func(h *Handoff, s *memoryStore) { h.Digest = "old" },
		func(h *Handoff, s *memoryStore) { s.replaceAt = 2 },
		func(h *Handoff, s *memoryStore) { s.list.Continue = "more" },
		func(h *Handoff, s *memoryStore) { s.readErr = errors.New("timeout") },
	} {
		h, s, want := inventory(t)
		change(&h, s)
		stable, err := h.Reconcile(t.Context(), s, want)
		require.Error(t, err)
		require.False(t, stable)
		require.Zero(t, s.writes)
	}
}

func (s *memoryStore) Delete(_ context.Context, name string, opts metav1.DeleteOptions) error {
	s.writes++
	if s.writeErr != nil {
		return s.writeErr
	}
	pre := opts.Preconditions
	for i, p := range s.list.Items {
		if p.Name == name && pre != nil && pre.UID != nil && pre.ResourceVersion != nil && *pre.UID == p.UID && *pre.ResourceVersion == p.ResourceVersion {
			s.list.Items = append(s.list.Items[:i], s.list.Items[i+1:]...)
			return nil
		}
	}
	return errors.New("unsafe delete")
}
func TestCleanupAfterBaselineReadback(t *testing.T) {
	for _, scenario := range []string{"normal", "namespace replaced", "conflict", "foreign owner", "list failed"} {
		t.Run(scenario, func(t *testing.T) {
			h, s, want := inventory(t)
			extra := networkPolicy(h.Name, "legacy")
			extra.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
			extra.UID, extra.ResourceVersion = "extra", "37"
			extra.Labels = map[string]string{"app.kubernetes.io/managed-by": "access-policy"}
			s.list.Items = []net.NetworkPolicy{extra}
			stable, err := h.Reconcile(t.Context(), s, want)
			require.NoError(t, err)
			require.False(t, stable)
			require.Len(t, s.list.Items, 2)
			switch scenario {
			case "namespace replaced":
				s.replaceAt = s.reads + 3
			case "conflict":
				s.writeErr = errors.New("resource version changed")
			case "foreign owner":
				s.list.Items[1].OwnerReferences = []metav1.OwnerReference{{UID: "foreign"}}
			case "list failed":
				s.readErr = errors.New("forbidden")
			}
			stable, err = h.Reconcile(t.Context(), s, want)
			require.False(t, stable)
			if scenario != "normal" {
				require.Error(t, err)
				require.Len(t, s.list.Items, 2)
				if scenario != "conflict" {
					require.Equal(t, 1, s.writes)
				}
				return
			}
			require.NoError(t, err)
			require.Len(t, s.list.Items, 1)
			require.Equal(t, want[0].Name, s.list.Items[0].Name)
			stable, err = h.Reconcile(t.Context(), s, want)
			require.NoError(t, err)
			require.True(t, stable)
			require.Equal(t, 2, s.writes)
		})
	}
}

func TestUpgradePreservesOnlyUnmeshedPlatformIngress(t *testing.T) {
	h, s, _ := inventory(t)
	h.Name = "os-framework"
	s.ns.Name = h.Name
	base, err := Baseline(h.Name)
	require.NoError(t, err)
	want := []net.NetworkPolicy{base, meshIngress(h.Name)}
	h.Digest = Digest(want)
	old := networkPolicy(h.Name, "os-system-np")
	old.UID, old.ResourceVersion = "existing", "9"
	old.Spec.PolicyTypes = []net.PolicyType{net.PolicyTypeIngress}
	old.Spec.Ingress = []net.NetworkPolicyIngressRule{{From: []net.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"component": "platform"}}}}}}
	s.list.Items = []net.NetworkPolicy{old}
	for step := 0; step < 5; step++ {
		done, err := h.Reconcile(t.Context(), s, want)
		require.NoError(t, err)
		require.Equal(t, step >= 3, done)
	}
	require.Len(t, s.list.Items, 3)
	got := s.list.Items[0]
	require.Equal(t, old.UID, got.UID)
	require.Equal(t, old.Spec.Ingress, got.Spec.Ingress)
	require.Equal(t, base.Spec.PodSelector, got.Spec.PodSelector)
}
