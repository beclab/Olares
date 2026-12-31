package projection

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Caller describes a verified workload in the installation registry.
type Caller struct {
	role      string
	addresses map[string]bool
	Instance  access.Instance
	Selector  map[string]string
}

func (c Caller) grant(l Listener, m access.HTTPMatch, managedReset bool) Grant {
	i := c.Instance
	g := Grant{Listener: l, Match: m, Namespace: i.Namespace, Account: i.Account, addresses: c.addresses}
	if managedReset && i.Application == "olares-app" && i.Account == "system-frontend" &&
		l.Selector["app"] == "authelia-backend" && l.Port == 9091 &&
		m.Method == "POST" && m.Path == tenantReset && g.tenant() != "" {
		g.resetRole = c.role
	}
	return g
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
	Request              *unstructured.Unstructured
	Record               access.Issuance
	OwnerUID, ManagerUID types.UID
	Approver             types.UID
}

func (b Binding) resolve() ([]access.HTTPMatch, []Caller, error) {
	if (b.Release == nil) == (b.Approval == nil) {
		return nil, nil, fmt.Errorf("ambiguous authorization source")
	}
	if b.Approval != nil {
		if !access.Current(b.Approval.Request, "AppAccessRequest") || !access.Current(b.Policy, "AppAccessPolicy") {
			return nil, nil, fmt.Errorf("incomplete instance snapshot")
		}
		state, _, _ := unstructured.NestedString(b.Policy.Object, "spec", "desiredState")
		if _, ok := access.ApprovalReference(b.Approval.Request); !ok || state == "Revoked" || b.Approval.Record.Revoked {
			return nil, nil, nil
		}
		if len(b.Callers) != 1 {
			return nil, nil, fmt.Errorf("instance approval requires one caller")
		}
		i := b.Callers[0].Instance
		if b.Registered[i.InstallationUID] != i {
			return nil, nil, fmt.Errorf("caller registration changed")
		}
		record, err := access.Issued(b.Approval.Request)
		if err != nil || record != b.Approval.Record {
			return nil, nil, fmt.Errorf("missing issuance receipt")
		}
		a := access.Application{Request: b.Approval.Request, Source: i, Set: b.Set, Target: b.Target, OwnerUID: b.Approval.OwnerUID, ManagerUID: b.Approval.ManagerUID}
		m, err := a.InstanceScope(b.Policy, b.Approval.Record, b.Approval.Approver)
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
	startup map[string]bool
	matched map[types.UID]map[string]string
	routes  map[types.UID][]string
	grants  []Grant
	Mesh    []unstructured.Unstructured
}

// Compile takes a complete inventory. Business grants never determine the
// lifetime of the baseline or of the protected listeners.
func Compile(namespaces map[string]types.UID, listeners []Listener, bindings []Binding) (Output, error) {
	var result Output
	for ns, uid := range namespaces {
		if ns == "" || uid == "" {
			return Output{}, fmt.Errorf("unknown managed namespace")
		}
	}
	for _, l := range listeners {
		if namespaces[l.Namespace] == "" {
			return Output{}, fmt.Errorf("unmanaged listener")
		}
	}

	var grants []Grant
	for _, b := range bindings {
		matches, callers, err := b.resolve()
		if err != nil {
			return Output{}, err
		}
		if len(callers) == 0 {
			continue
		}
		if result.matched == nil {
			result.matched = map[types.UID]map[string]string{}
			result.routes = map[types.UID][]string{}
			result.startup = map[string]bool{}
		}
		id := b.Policy.GetUID()
		if _, duplicate := result.matched[id]; duplicate {
			return Output{}, fmt.Errorf("duplicate policy binding")
		}
		result.matched[id] = map[string]string{}
		// Priority affects scheduling only, after resolving the complete grant.
		startup := b.Release != nil && b.Policy.GetAnnotations()[access.Group+"/priority"] == "startup"
		r := b.Target
		if err := r.Validate(b.Set, b.Endpoints); err != nil {
			return Output{}, err
		}
		pin, err := access.PublishedReceiver(b.Set)
		if err != nil || !reflect.DeepEqual(pin.Pin(), r.Pin()) {
			return Output{}, fmt.Errorf("unpublished receiver")
		}
		if namespaces[r.Namespace] != r.NamespaceUID || len(matches) == 0 {
			return Output{}, fmt.Errorf("invalid target scope")
		}
		l := Listener{Namespace: r.Namespace, Workload: r.WorkloadUID, Port: r.TargetPort, Selector: r.Selector}
		capabilities, _, _ := unstructured.NestedStringSlice(b.Policy.Object, "spec", "system", "capabilities")
		managedReset := b.Release != nil && slices.Contains(capabilities, "auth-reset-password")
		for _, caller := range callers {
			i := caller.Instance
			if _, duplicate := result.matched[id][i.Namespace]; duplicate {
				return Output{}, fmt.Errorf("ambiguous caller namespace")
			}
			result.matched[id][i.Namespace] = i.Digest()
			if i.NamespaceUID == "" || namespaces[i.Namespace] != i.NamespaceUID || i.WorkloadUID == "" || i.AccountUID == "" || i.InstallationUID == "" || i.Owner == "" {
				return Output{}, fmt.Errorf("unbound source")
			}
			for _, m := range matches {
				g := caller.grant(l, m, managedReset)
				if b.Approval != nil && access.Standalone(b.Set) && g.tenant() == "" {
					// All approved callers can use the declared Service without
					// identity headers. Preserve the existing optional AppID match
					// for platform callers, bound to their own mTLS identity.
					g.service = r.Service
					if i.NamespaceType == "Platform" {
						grants = append(grants, g)
						result.routes[id] = append(result.routes[id], g.routeName())
						g.application = i.Application
					}
				}
				grants = append(grants, g)
				name := g.routeName()
				result.routes[id] = append(result.routes[id], name)
				if startup {
					result.startup[name] = true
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
