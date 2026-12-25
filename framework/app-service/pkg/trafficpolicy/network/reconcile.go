package network

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/telemetry"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

// Keep the plan bound to the namespace and the installation that produced it.
// Read the API directly, never infer absence from an unsynced watch.
type Plan struct {
	namespace    *core.Namespace
	installation types.UID
	policies     map[string]*net.NetworkPolicy
	isolate      bool
}

func (c *Catalog) Plan(in Inputs, installation types.UID) (*Plan, error) {
	if installation == "" {
		return nil, fmt.Errorf("missing installation UID")
	}
	policies, err := c.Compile(in)
	if err != nil {
		return nil, err
	}
	p := &Plan{namespace: in.Namespace.DeepCopy(), installation: installation, policies: map[string]*net.NetworkPolicy{}, isolate: in.Isolate}
	for i := range policies {
		rule := &policies[i]
		if p.policies[rule.Name] != nil {
			return nil, fmt.Errorf("conflicting policy %s", rule.Name)
		}
		rule.Annotations[InstallationKey] = string(installation)
		normalize(&rule.Spec)
		p.policies[rule.Name] = rule
	}
	return p, nil
}

func normalize(spec *net.NetworkPolicySpec) {
	for _, r := range spec.Ingress {
		defaultPorts(r.Ports)
	}
}
func defaultPorts(ports []net.NetworkPolicyPort) {
	for i := range ports {
		if ports[i].Protocol == nil {
			ports[i].Protocol = ptr.To(core.ProtocolTCP)
		}
	}
}

func (p *Plan) check(ctx context.Context, k kubernetes.Interface) error {
	ns, err := k.CoreV1().Namespaces().Get(ctx, p.namespace.Name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if !active(ns) || ns.UID != p.namespace.UID || !maps.Equal(ns.Labels, p.namespace.Labels) {
		return fmt.Errorf("namespace identity changed")
	}
	return nil
}

func ingressOnly(s net.NetworkPolicySpec) bool {
	return len(s.PolicyTypes) == 1 && s.PolicyTypes[0] == net.PolicyTypeIngress && len(s.Egress) == 0
}

// Before centralization the namespace reconciler wrote unlabelled ingress
// policies. Only recognize its reserved names in a protected Olares scope.
// Helm releases and other owners cannot be adopted during isolation.
func (p *Plan) priorGrant(v *net.NetworkPolicy) bool {
	if !managed(p.namespace) || len(v.Annotations) > 0 {
		return false
	}
	switch v.Name {
	case UpstreamIngress, ProxyIngress:
		return v.Labels[ManagedBy] == "app-service" && v.Labels["app.kubernetes.io/component"] == "route-control"
	case "app-np", "others-np", "user-space-np", "user-system-np", "shared-np", "shared-entrance-np", "system-provider-np", "middleware-np":
		return len(v.Labels) == 0
	}
	return false
}

func (p *Plan) inventory(list *net.NetworkPolicyList) (map[string]*net.NetworkPolicy, error) {
	if list == nil || list.ResourceVersion == "" || list.Continue != "" || len(p.policies) == 0 {
		return nil, fmt.Errorf("incomplete policy inventory")
	}
	live := map[string]*net.NetworkPolicy{}
	for i := range list.Items {
		v := &list.Items[i]
		if security.IsUnderLayerNamespace(p.namespace.Name) && p.policies[v.Name] == nil {
			continue
		}
		if v.Namespace != p.namespace.Name || v.UID == "" || v.ResourceVersion == "" || live[v.Name] != nil || v.DeletionTimestamp != nil || len(v.OwnerReferences) > 0 || len(v.Finalizers) > 0 {
			return nil, fmt.Errorf("unstable or externally controlled policy %s", v.Name)
		}
		// A deny policy cannot override an existing allow. Withdraw both
		// current and recognized pre-controller grants after installing it.
		owned := v.Labels[ManagedBy] == Executor && v.Labels[ScopeLabel] == string(p.namespace.UID) && v.Annotations[InstallationKey] == string(p.installation)
		if p.isolate && !p.priorGrant(v) && !owned {
			if p.policies[v.Name] != nil {
				return nil, fmt.Errorf("foreign policy %s during isolation", v.Name)
			}
			continue
		}
		// Only the legacy underlay baseline predates controller ownership.
		if !owned && (v.Name == wizardPolicy || strings.HasPrefix(v.Name, directPrefix) ||
			(security.IsUnderLayerNamespace(p.namespace.Name) && v.Name != "underlayer-system-np")) {
			return nil, fmt.Errorf("foreign network policy %s", v.Name)
		}
		if p.policies[v.Name] != nil && (v.Annotations["meta.helm.sh/release-name"] != "" || v.Annotations["helm.sh/hook"] != "") {
			return nil, fmt.Errorf("release name collision %s", v.Name)
		}
		normalize(&v.Spec)
		if !ingressOnly(v.Spec) {
			return nil, fmt.Errorf("unmapped outbound isolation %s", v.Name)
		}
		live[v.Name] = v
	}
	return live, nil
}

func metadataMatches(got, want map[string]string) bool {
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

// Return true only after reading back every desired object and confirming
// the absence of extras. A failed write invalidates this snapshot.
func (p *Plan) apply(ctx context.Context, k kubernetes.Interface, list *net.NetworkPolicyList) (bool, error) {
	api := k.NetworkingV1().NetworkPolicies(p.namespace.Name)
	live, err := p.inventory(list)
	if err != nil {
		return false, err
	}
	// Direct grants are additive. Once mesh isolation is live, withdraw
	// removed listeners before publishing replacements, even on retries.
	if base := live["mesh-inbound"]; base != nil && p.policies[base.Name] != nil && equality.Semantic.DeepEqual(base.Spec, p.policies[base.Name].Spec) {
		for name, old := range live {
			if isDirect(old) && p.policies[name] == nil {
				return false, p.remove(ctx, k, old)
			}
		}
	}
	changed := false
	keys := slices.Sorted(maps.Keys(p.policies))
	// Admit intra-namespace traffic before narrowing the grants that covered it.
	if i := slices.Index(keys, SameNamespace); i > 0 {
		keys = slices.Insert(slices.Delete(keys, i, i+1), 0, SameNamespace)
	}
	for _, key := range keys {
		want, old := p.policies[key], live[key]
		delete(live, key)
		if old != nil && equality.Semantic.DeepEqual(old.Spec, want.Spec) && metadataMatches(old.Labels, want.Labels) && metadataMatches(old.Annotations, want.Annotations) {
			continue
		}
		if err = p.check(ctx, k); err != nil {
			return false, err
		}
		if old == nil {
			_, err = api.Create(ctx, want.DeepCopy(), meta.CreateOptions{FieldValidation: meta.FieldValidationStrict})
			telemetry.Write("NetworkPolicy", "create", err)
		} else {
			old.Spec = want.Spec
			if old.Labels == nil {
				old.Labels = map[string]string{}
			}
			if old.Annotations == nil {
				old.Annotations = map[string]string{}
			}
			maps.Copy(old.Labels, want.Labels)
			maps.Copy(old.Annotations, want.Annotations)
			_, err = api.Update(ctx, old, meta.UpdateOptions{FieldValidation: meta.FieldValidationStrict})
			telemetry.Write("NetworkPolicy", "update", err)
		}
		if err != nil {
			return false, err
		}
		changed = true
	}
	if changed {
		return false, nil
	}
	// Prune only after a complete readback includes every replacement.
	if len(live) == 0 {
		return true, nil
	}
	return false, p.remove(ctx, k, live[slices.Min(slices.Collect(maps.Keys(live)))])
}

func (p *Plan) remove(ctx context.Context, k kubernetes.Interface, old *net.NetworkPolicy) error {
	if err := p.check(ctx, k); err != nil {
		return err
	}
	return telemetry.Write("NetworkPolicy", "delete", k.NetworkingV1().NetworkPolicies(p.namespace.Name).Delete(ctx, old.Name, meta.DeleteOptions{
		Preconditions: &meta.Preconditions{UID: &old.UID, ResourceVersion: &old.ResourceVersion},
	}))
}

var releaseCatalog = sync.OnceValues(Load)

// ProtectedIngress returns fresh copies of the two restricted transports.
// The protected namespace must never receive the generic mesh-wide rule.
func ProtectedIngress() ([]net.NetworkPolicy, error) {
	c, err := releaseCatalog()
	if err != nil {
		return nil, err
	}
	return c.protectedIngress(), nil
}

func (c *Catalog) protectedIngress() []net.NetworkPolicy {
	var out []net.NetworkPolicy
	for _, name := range []string{"integration-mesh-inbound", "infisical-mesh-inbound"} {
		p := c.policies[name]
		p.Namespace = "os-protected"
		out = append(out, *p.DeepCopy())
	}
	return out
}

// MatchesTransportException compares the complete peer, target and port
// selectors with the release templates. The native writer separately binds
// the JWKS port to the live Service and L4 hosts to enrolled node addresses.
func MatchesTransportException(p *net.NetworkPolicy) bool {
	if p == nil || len(p.Spec.Ingress) != 1 {
		return false
	}
	c, err := releaseCatalog()
	if err != nil || p.Annotations[TemplateKey] != c.Digest {
		return false
	}
	var want net.NetworkPolicy
	rule := p.Spec.Ingress[0]
	if isDirect(p) {
		return validDirectPolicy(p)
	}
	if p.Name == SameNamespace {
		return !isInfrastructure(p.Namespace) && equality.Semantic.DeepEqual(p.Spec, c.policies[SameNamespace].Spec)
	}
	if p.Name == wizardPolicy {
		if len(rule.From) != 1 || rule.From[0].IPBlock == nil {
			return false
		}
		cidr := rule.From[0].IPBlock.CIDR
		if !validLAN(cidr) || !strings.HasPrefix(p.Namespace, "user-space-") {
			return false
		}
		return equality.Semantic.DeepEqual(p.Spec, wizardIngress(p.Namespace, cidr).Spec)
	}
	switch p.Namespace + "/" + p.Name {
	case "os-framework/files-np":
		want = c.policies["files-np"]
	case "os-framework/" + KeysIngress:
		if len(rule.Ports) != 1 || rule.Ports[0].Port == nil {
			return false
		}
		port := rule.Ports[0].Port.IntVal
		if !validJWKSPort(port) {
			return false
		}
		template := c.policies["os-framework/"+KeysIngress]
		want = *template.DeepCopy()
		want.Spec.Ingress[0].Ports[0].Port.IntVal = port
	case "os-gateway/entry-l4":
		var hosts []string
		for _, peer := range rule.From {
			if peer.IPBlock == nil {
				return false
			}
			host, _, _ := strings.Cut(peer.IPBlock.CIDR, "/")
			hosts = append(hosts, host)
		}
		want, err = access.EntryIngress(hosts)
		if err != nil {
			return false
		}
	default:
		return false
	}
	return equality.Semantic.DeepEqual(p.Spec, want.Spec)
}

// ReadyForRoute rejects stale receipts, even across same-name recreations.
func ReadyForRoute(p *net.NetworkPolicy, ns *core.Namespace, key, proof string) bool {
	if p == nil || !managed(ns) || p.DeletionTimestamp != nil || p.Labels[ScopeLabel] != string(ns.UID) || p.Labels[ManagedBy] != Executor || p.Namespace != ns.Name || key == "" || proof == "" {
		return false
	}
	c, err := releaseCatalog()
	if err != nil || (p.Name != UpstreamIngress && p.Name != ProxyIngress) || p.Annotations[TemplateKey] != c.Digest || p.Annotations[InstallationKey] == "" {
		return false
	}
	want := c.policies[p.Name]
	partitionIngress(&want, ns)
	if !equality.Semantic.DeepEqual(p.Spec, want.Spec) {
		return false
	}
	var refs map[string]string
	return json.Unmarshal([]byte(p.Annotations[RouteKey]), &refs) == nil && refs[key] == proof
}

// Losing the last business label must not leave an old tenant's ingress
// grants behind. Never create or prune in an unclassified namespace. The
// admission guard only allows clearing ingress on our own previous objects.
func (e *executor) withdrawOrphans(ctx context.Context, ns *core.Namespace, list *net.NetworkPolicyList) error {
	for i := range list.Items {
		p := &list.Items[i]
		if p.Labels[ManagedBy] != Executor || p.Labels[ScopeLabel] != string(ns.UID) || p.Annotations[InstallationKey] != string(e.Installation) ||
			p.DeletionTimestamp != nil || len(p.OwnerReferences)+len(p.Finalizers) > 0 || !ingressOnly(p.Spec) || len(p.Spec.Ingress) == 0 {
			continue
		}
		current, err := e.kube.CoreV1().Namespaces().Get(ctx, ns.Name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if current.UID != ns.UID || !active(current) || managed(current) {
			continue
		}
		p.Spec.Ingress = nil
		if _, err = e.kube.NetworkingV1().NetworkPolicies(ns.Name).Update(ctx, p, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	return nil
}
