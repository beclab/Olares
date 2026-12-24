package projection

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Caller describes a verified workload in the installation registry.
type Caller struct {
	Instance access.Instance
	Selector map[string]string
}

// Binding combines the live objects with independently verified snapshots.
// A system release and a third-party issuance are mutually exclusive.
type Binding struct {
	Set, Policy *unstructured.Unstructured
	Target      access.Receiver
	Endpoints   access.Endpoints
	Callers     []Caller
	Registered  map[types.UID]access.Instance
	Release     *access.SystemRelease
	Approval    *Approval
}

type Approval struct {
	Request  *unstructured.Unstructured
	Record   access.Issuance
	Approver types.UID
}

func (b Binding) resolve(now time.Time) ([]access.HTTPMatch, []Caller, error) {
	if (b.Release == nil) == (b.Approval == nil) {
		return nil, nil, fmt.Errorf("ambiguous authorization source")
	}
	if b.Approval != nil {
		if now.IsZero() || !access.Current(b.Approval.Request, "AppAccessRequest") || !access.Current(b.Policy, "AppAccessPolicy") {
			return nil, nil, fmt.Errorf("incomplete instance snapshot")
		}
		state, _, _ := unstructured.NestedString(b.Policy.Object, "spec", "desiredState")
		if _, ok := access.ApprovalReference(b.Approval.Request, now); !ok || state == "Revoked" || b.Approval.Record.Revoked {
			return nil, nil, nil
		}
		if len(b.Callers) != 1 {
			return nil, nil, fmt.Errorf("instance approval requires one caller")
		}
		i := b.Callers[0].Instance
		if b.Registered[i.InstallationUID] != i {
			return nil, nil, fmt.Errorf("caller registration changed")
		}
		a := access.Application{Request: b.Approval.Request, Source: i, Set: b.Set, Target: b.Target}
		m, err := a.InstanceScope(b.Policy, b.Approval.Record, b.Approval.Approver, now)
		return m, b.Callers, err
	}
	byID := map[types.UID]Caller{}
	var live []access.Instance
	for _, c := range b.Callers {
		id := c.Instance.InstallationUID
		if _, exists := byID[id]; exists {
			return nil, nil, fmt.Errorf("duplicate caller observation")
		}
		byID[id] = c
		live = append(live, c.Instance)
	}
	matches, accepted, err := b.Release.SystemScope(b.Set, b.Policy, b.Registered, live)
	if errors.Is(err, access.ErrSourceNotAllowed) {
		// Still converge the deny listener and remove any obsolete grants.
		return nil, nil, nil
	}
	var callers []Caller
	for _, i := range accepted {
		callers = append(callers, byID[i.InstallationUID])
	}
	return matches, callers, err
}

type Output struct {
	matched map[types.UID]map[string]string
	routes  map[types.UID][]string
	grants  []Grant
	Network []net.NetworkPolicy
	Mesh    []unstructured.Unstructured
}

// Compile takes a complete inventory. Business grants never determine the
// lifetime of the baseline or of the protected listeners.
func Compile(namespaces map[string]types.UID, listeners []Listener, bindings []Binding, now time.Time) (Output, error) {
	var result Output
	for _, ns := range slices.Sorted(maps.Keys(namespaces)) {
		policies, err := accessNetwork(ns)
		if err != nil || namespaces[ns] == "" {
			return Output{}, fmt.Errorf("unknown managed namespace")
		}
		result.Network = append(result.Network, policies...)
	}
	for _, l := range listeners {
		if namespaces[l.Namespace] == "" {
			return Output{}, fmt.Errorf("unmanaged listener")
		}
	}

	var grants []Grant
	for _, b := range bindings {
		matches, callers, err := b.resolve(now)
		if err != nil {
			return Output{}, err
		}
		if len(callers) == 0 {
			continue
		}
		if result.matched == nil {
			result.matched = map[types.UID]map[string]string{}
			result.routes = map[types.UID][]string{}
		}
		id := b.Policy.GetUID()
		if _, duplicate := result.matched[id]; duplicate {
			return Output{}, fmt.Errorf("duplicate policy binding")
		}
		result.matched[id] = map[string]string{}
		r := b.Target
		if err := r.Validate(b.Set, b.Endpoints); err != nil {
			return Output{}, err
		}
		if namespaces[r.Namespace] != r.NamespaceUID || len(matches) == 0 {
			return Output{}, fmt.Errorf("invalid target scope")
		}
		l := Listener{Namespace: r.Namespace, Workload: r.WorkloadUID, Port: r.TargetPort, Selector: r.Selector}
		for _, caller := range callers {
			i := caller.Instance
			if _, duplicate := result.matched[id][i.Namespace]; duplicate {
				return Output{}, fmt.Errorf("ambiguous caller namespace")
			}
			result.matched[id][i.Namespace] = callerDigest(i)
			if i.NamespaceUID == "" || namespaces[i.Namespace] != i.NamespaceUID || i.WorkloadUID == "" || i.AccountUID == "" || i.InstallationUID == "" || i.Owner == "" {
				return Output{}, fmt.Errorf("unbound source")
			}
			for _, m := range matches {
				g := Grant{Listener: l, Match: m, Namespace: i.Namespace, Account: i.Account}
				grants = append(grants, g)
				if b.Release != nil {
					result.routes[id] = append(result.routes[id], g.routeName())
				}
			}
		}
	}
	mesh, err := Mesh(listeners, grants)
	if err != nil {
		return Output{}, err
	}

	result.Mesh = mesh
	result.grants = grants
	return result, nil
}
