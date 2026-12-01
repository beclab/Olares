package mesh

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type trafficGroupCutover struct {
	// Each legacy entry attests the exact observed object. A null value
	// attests absence on a fresh install or after an earlier cutover.
	LegacyPolicies      map[string]*legacyHTTPPolicyRevision `json:"legacyPolicies"`
	ReplacementPolicies map[string]legacyHTTPPolicyRevision  `json:"replacementPolicies"`
}

type TrafficGroupRetirement struct {
	Retired      sets.Set[string]
	Replacements security.NetworkPolicies
}

// RetireTrafficGroupLegacyPolicies stops the namespace writer for the named
// policies after testing traffic with the replacement set alone. The platform
// records both sides in the same ConfigMap used for first egress isolation.
func RetireTrafficGroupLegacyPolicies(ctx context.Context, c client.Client, r client.Reader, ns *corev1.Namespace, legacy security.NetworkPolicies, appServiceScoped bool) (TrafficGroupRetirement, error) {
	var retirement TrafficGroupRetirement
	var record corev1.ConfigMap
	if err := r.Get(ctx, EgressReadinessConfig, &record); err != nil {
		return retirement, client.IgnoreNotFound(err)
	}
	raw := record.Data[ns.Name]
	if raw == "" {
		return retirement, nil
	}
	var plan egressReadiness
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return retirement, fmt.Errorf("decode traffic-group cutover evidence: %w", err)
	}
	cutover := plan.TrafficGroupCutover
	if cutover == nil {
		return retirement, nil
	}
	if ns.UID == "" || ns.UID != plan.NamespaceUID || len(cutover.LegacyPolicies) == 0 {
		return retirement, fmt.Errorf("traffic-group cutover must identify the namespace and its legacy policies")
	}

	retired := sets.New[string]()
	for _, policy := range legacy {
		name := security.NamespaceIngressPolicyName(policy.Name)
		_, oldRecord := cutover.LegacyPolicies[policy.Name]
		_, currentRecord := cutover.LegacyPolicies[name]
		if (oldRecord || currentRecord) && !security.NetworkPolicyIsolatesEgress(policy) {
			retired.Insert(name)
		}
	}
	if retired.Len() != len(cutover.LegacyPolicies) {
		return retirement, fmt.Errorf("traffic-group cutover includes policies outside the current namespace ingress writer")
	}

	var policies netv1.NetworkPolicyList
	if err := r.List(ctx, &policies, client.InNamespace(ns.Name)); err != nil {
		return retirement, err
	}
	var remove []netv1.NetworkPolicy
	replacements := make(map[string]*netv1.NetworkPolicy, len(policies.Items))
	for i := range policies.Items {
		policy := &policies.Items[i]
		if !retired.Has(security.NamespaceIngressPolicyName(policy.Name)) {
			replacements[policy.Name] = policy
			continue
		}
		revision := cutover.LegacyPolicies[policy.Name]
		if revision == nil || !matchesPolicyRevision(policy, *revision) ||
			security.NetworkPolicyIsolatesEgress(policy) || security.IsAppServiceManagedExternalNP(policy) ||
			policy.Labels[security.RouteControlManagedByLabel] != "" ||
			len(policy.OwnerReferences) != 0 || policy.Annotations["meta.helm.sh/release-name"] != "" ||
			policy.Annotations["helm.sh/hook"] != "" {
			return retirement, fmt.Errorf("legacy NetworkPolicy %s has changed or belongs to another writer", policy.Name)
		}
		remove = append(remove, *policy)
	}
	for _, policy := range security.BuildTrafficGroupIsolationBundle(ns.Name) {
		if _, ok := cutover.ReplacementPolicies[policy.Name]; !ok {
			return retirement, fmt.Errorf("traffic-group cutover lacks replacement NetworkPolicy %s", policy.Name)
		}
		if appServiceScoped {
			ExcludeAppServiceHTTPPods(&policy)
		}
		live := replacements[policy.Name]
		if !security.IsTrafficGroupManagedNP(live) || !apiequality.Semantic.DeepEqual(live.Spec, policy.Spec) {
			return retirement, fmt.Errorf("replacement NetworkPolicy %s does not match the managed traffic-group bundle", policy.Name)
		}
	}
	for name, revision := range cutover.ReplacementPolicies {
		policy := replacements[name]
		if policy == nil || !matchesPolicyRevision(policy, revision) {
			return retirement, fmt.Errorf("replacement NetworkPolicy %s is missing or has changed", name)
		}
		retirement.Replacements = append(retirement.Replacements, policy)
	}
	if len(remove) > 0 {
		if err := validateEgressReadiness(ctx, r, ns, plan, false); err != nil {
			return retirement, err
		}
	}
	for _, policy := range remove {
		if err := c.Delete(ctx, &policy, client.Preconditions{UID: &policy.UID, ResourceVersion: &policy.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return retirement, fmt.Errorf("retire legacy NetworkPolicy %s: %w", policy.Name, err)
		}
	}
	retirement.Retired = retired
	return retirement, nil
}

func matchesPolicyRevision(policy *netv1.NetworkPolicy, revision legacyHTTPPolicyRevision) bool {
	return policy.UID != "" && policy.ResourceVersion != "" && policy.DeletionTimestamp.IsZero() &&
		policy.UID == revision.UID && policy.ResourceVersion == revision.ResourceVersion
}
