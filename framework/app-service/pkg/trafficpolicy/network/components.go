package network

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	componentPrefix = "olares-"
	inventoryKey    = "helm.json"
	inventoryHash   = "helm.sha256"
	completedKey    = "access.olares.io/helm-complete"
)

// The protected receipt contains only approved native specs. It is never
// reconstructed from replacements: a drifted replacement must be repaired.
type helmGrant struct {
	Scope    types.UID         `json:"scope"`
	Source   types.UID         `json:"source"`
	Revision string            `json:"revision"`
	Policy   net.NetworkPolicy `json:"policy"`
}

type helmInventory struct {
	Installation types.UID            `json:"installation"`
	Revision     string               `json:"revision"`
	Grants       map[string]helmGrant `json:"grants"`
}

// Admission binds new writes to the installer. Check the object again on
// readback, including old system releases that predate the admission policy.
func helmSource(p *net.NetworkPolicy, legacy bool) bool {
	if p.UID == "" || p.ResourceVersion == "" || p.DeletionTimestamp != nil ||
		len(p.OwnerReferences)+len(p.Finalizers) != 0 || p.Labels[ManagedBy] == Executor {
		return false
	}
	if hook := p.Annotations["helm.sh/hook"]; hook != "" {
		deletion := p.Annotations["helm.sh/hook-delete-policy"]
		return hook == "pre-install,pre-upgrade" && (deletion == "" || deletion == "before-hook-creation")
	}
	release := p.Annotations["meta.helm.sh/release-name"]
	if p.Labels[ManagedBy] == "Helm" && (release == "os-platform" || release == "os-framework") &&
		p.Annotations["meta.helm.sh/release-namespace"] == release {
		return true
	}
	// 1.12.9 mesh injection sometimes replaced the original Helm labels.
	return legacy && (p.Namespace == "os-mesh" || p.Namespace == "os-gateway") &&
		p.Labels[ManagedBy] == "app-service" && p.Labels["app.kubernetes.io/component"] == "linkerd-mesh" &&
		p.Labels["app.kubernetes.io/name"] == "app-gateway"
}

func validComponent(p *net.NetworkPolicy) bool {
	if !slices.Contains(platformNamespaces, p.Namespace) || p.Name == "" || len(validation.IsDNS1123Subdomain(componentPrefix+p.Name)) > 0 {
		return false
	}
	if _, reserved := required[p.Name]; reserved || p.Name == KeysIngress || p.Name == "mesh-control" || len(p.Spec.Ingress) == 0 || validateSpec(p) != nil {
		return false
	}
	for _, rule := range p.Spec.Ingress {
		for _, peer := range rule.From {
			ns := peer.NamespaceSelector
			if peer.IPBlock != nil || (ns != nil && len(ns.MatchLabels)+len(ns.MatchExpressions) == 0) {
				return false
			}
		}
	}
	return true
}

func readInventory(cm *core.ConfigMap, installation types.UID) (helmInventory, error) {
	data := cm.Data[inventoryKey]
	var state helmInventory
	if data == "" && cm.Data[inventoryHash] == "" && cm.Data["installation"] == "" {
		return helmInventory{Installation: installation, Grants: make(map[string]helmGrant)}, nil
	}
	if data == "" || digest(data) != cm.Data[inventoryHash] || json.Unmarshal([]byte(data), &state) != nil ||
		state.Installation != installation || state.Revision == "" || state.Grants == nil {
		return state, fmt.Errorf("invalid Helm policy inventory")
	}
	for key, grant := range state.Grants {
		p := &grant.Policy
		if key != p.Namespace+"/"+p.Name || grant.Scope == "" || grant.Source == "" || !validComponent(p) {
			return state, fmt.Errorf("invalid stored component policy %s", key)
		}
	}
	return state, nil
}

// Only a successful full system release can retire a previously approved
// grant by omission. An interrupted upgrade, Hook recreation or lost watch
// must not remove the last known good grant. Each namespace UID is isolated.
func (e *executor) components(cm *core.ConfigMap, spaces []core.Namespace, live map[string]*net.NetworkPolicyList, selected changeSet) (*Catalog, string, error) {
	state, err := readInventory(cm, e.Installation)
	if err != nil {
		return nil, "", err
	}
	scopes := make(map[string]types.UID)
	for i := range spaces {
		ns := &spaces[i]
		if selected.includes(ns.Name) && active(ns) && slices.Contains(platformNamespaces, ns.Name) {
			if owner := ns.Annotations["meta.helm.sh/release-name"]; owner != "" && (owner != "settings" || ns.Annotations["meta.helm.sh/release-namespace"] != "default") {
				return nil, "", fmt.Errorf("untrusted platform namespace %s", ns.Name)
			}
			scopes[ns.Name] = ns.UID
		}
	}
	for key, g := range state.Grants {
		if selected.includes(g.Policy.Namespace) && scopes[g.Policy.Namespace] != g.Scope {
			delete(state.Grants, key)
		}
	}
	for ns, uid := range scopes {
		if live[ns] == nil {
			return nil, "", fmt.Errorf("missing policy inventory for %s", ns)
		}
		for i := range live[ns].Items {
			p := &live[ns].Items[i]
			if state.Revision == "" && p.Labels[ManagedBy] == Executor && p.Annotations[InstallationKey] == string(e.Installation) && strings.HasPrefix(p.Name, componentPrefix) {
				return nil, "", fmt.Errorf("missing inventory for managed policy %s/%s", ns, p.Name)
			}
			if p.Namespace != ns || !helmSource(p, state.Revision == "") || !validComponent(p) {
				continue
			}
			key := ns + "/" + p.Name
			rev := e.Revision
			if state.Revision != e.Revision {
				// Publications already present at rollout startup are from
				// the previous version, before the new Helm run can begin.
				rev = state.Revision
			}
			if prior, ok := state.Grants[key]; ok && prior.Source == p.UID {
				rev = prior.Revision
			}
			ref := net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: p.Name, Namespace: ns}, Spec: *p.Spec.DeepCopy()}
			if class := p.Labels[ClassLabel]; class != "" {
				ref.Labels = map[string]string{ClassLabel: class}
			}
			state.Grants[key] = helmGrant{Scope: uid, Source: p.UID, Revision: rev, Policy: ref}
		}
	}
	state.Revision = e.Revision
	turn := *e.catalog
	turn.components = make(map[string][]net.NetworkPolicy)
	turn.profiles = maps.Clone(required)
	for _, key := range slices.Sorted(maps.Keys(state.Grants)) {
		g := state.Grants[key]
		if selected.includes(g.Policy.Namespace) && cm.Annotations[completedKey] == e.Revision && g.Revision != e.Revision {
			delete(state.Grants, key)
			continue
		}
		p := g.Policy
		p.TypeMeta = meta.TypeMeta{APIVersion: net.SchemeGroupVersion.String(), Kind: "NetworkPolicy"}
		k := p.Namespace + "/" + componentPrefix + p.Name
		if _, collision := state.Grants[k]; collision {
			return nil, "", fmt.Errorf("component policy name conflict %s", k)
		}
		turn.profiles[k] = componentProfile(&p)
		p.Labels = nil
		turn.components[p.Namespace] = append(turn.components[p.Namespace], p)
	}
	raw, err := json.Marshal(state)
	return &turn, string(raw), err
}
