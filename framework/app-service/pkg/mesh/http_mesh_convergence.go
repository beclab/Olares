package mesh

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const HTTPMeshNamespaceUIDAnnotation = "traffic.olares.io/http-mesh-namespace-uid"
const httpMeshStagedAnnotation = "traffic.olares.io/http-mesh-staged"
const HTTPMeshConvergenceLabel = "traffic.olares.io/http-mesh-convergence"
const HTTPMeshDefaultDenyLabel = "traffic.olares.io/http-mesh-default-deny"

func httpMeshRequiresDefaultDeny(ns *corev1.Namespace) bool {
	return ns.Labels[HTTPMeshDefaultDenyLabel] == "required" ||
		(ns.Labels[HTTPMeshConvergenceLabel] == "required" && ns.Labels[constants.AppSharedLabel] != constants.AppSharedTrue)
}

// HTTPMeshNamespaceInboundPolicy returns the enforced fallback for enrolled Pods.
func HTTPMeshNamespaceInboundPolicy(ns *corev1.Namespace) string {
	if httpMeshRequiresDefaultDeny(ns) {
		return "deny"
	}
	if ns.Labels[HTTPMeshConvergenceLabel] == "required" {
		return InboundPolicyClusterAuthenticated
	}
	return ""
}

func eligibleHTTPMeshNamespace(ns *corev1.Namespace) bool {
	return ns.DeletionTimestamp.IsZero() && security.InferTrafficGroup(ns.Name) == security.TrafficGroupApp &&
		!security.IsUnderLayerNamespace(ns.Name) && !security.IsPublicNamespace(ns.Name) &&
		ns.Labels[security.NamespaceMiddlewareLabel] != "true"
}

// httpMeshConvergenceIntent reads the platform-owned namespace attestation.
func httpMeshConvergenceIntent(ctx context.Context, r client.Reader, ns *corev1.Namespace) (*egressReadiness, error) {
	var cm corev1.ConfigMap
	if err := r.Get(ctx, EgressReadinessConfig, &cm); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	raw, exists := cm.Data[ns.Name]
	if !exists {
		return nil, nil
	}
	var plan egressReadiness
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return nil, fmt.Errorf("decode HTTP mesh convergence attestation: %w", err)
	}
	if !plan.HTTPMeshConvergence {
		return nil, nil
	}
	if ns.UID == "" || ns.UID != plan.NamespaceUID {
		return nil, fmt.Errorf("HTTP mesh convergence attestation is for a different namespace UID")
	}
	if ns.Labels[HTTPMeshConvergenceLabel] != "required" {
		return nil, fmt.Errorf("HTTP mesh convergence requires the namespace admission gate")
	}
	return &plan, nil
}

// OwnsHTTPMeshNetworkPolicy ties the policy to this incarnation of a namespace.
func OwnsHTTPMeshNetworkPolicy(np *netv1.NetworkPolicy, ns *corev1.Namespace) bool {
	return ns.UID != "" && np.Name == security.HTTPMeshNetworkPolicyName && np.Namespace == ns.Name &&
		np.Labels[security.RouteControlManagedByLabel] == security.RouteControlManagedByValue &&
		np.Annotations[HTTPMeshNamespaceUIDAnnotation] == string(ns.UID) &&
		np.DeletionTimestamp.IsZero()
}

// HTTPMeshTransportConverged is used by writers before withdrawing a projected
// transport leg. A completed cutover requires renewed evidence if its record is lost.
func HTTPMeshTransportConverged(ctx context.Context, r client.Reader, namespace string) (bool, error) {
	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: namespace}, &ns); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if !eligibleHTTPMeshNamespace(&ns) {
		return false, nil
	}
	plan, err := httpMeshConvergenceIntent(ctx, r, &ns)
	if err != nil {
		return false, err
	}
	var np netv1.NetworkPolicy
	if err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: security.HTTPMeshNetworkPolicyName}, &np); err != nil {
		if apierrors.IsNotFound(err) && (plan == nil || plan.ReplacementPolicyUID == "") {
			return false, nil
		}
		return false, fmt.Errorf("read HTTP mesh NetworkPolicy: %w", err)
	}
	if plan == nil {
		if OwnsHTTPMeshNetworkPolicy(&np, &ns) {
			return false, checkHTTPMeshStaging(&np)
		}
		return false, nil
	}
	if !OwnsHTTPMeshNetworkPolicy(&np, &ns) {
		return false, fmt.Errorf("HTTP mesh NetworkPolicy %s/%s has unexpected ownership", np.Namespace, np.Name)
	}
	if plan.ReplacementPolicyUID == "" {
		return false, checkHTTPMeshStaging(&np)
	}
	if np.UID != plan.ReplacementPolicyUID {
		return false, fmt.Errorf("HTTP mesh NetworkPolicy %s/%s no longer matches the attested UID", np.Namespace, np.Name)
	}
	if !security.HasHTTPMeshTransport(&np) {
		return false, fmt.Errorf("HTTP mesh NetworkPolicy %s/%s differs from the required transport", np.Namespace, np.Name)
	}
	return true, nil
}

// PrepareHTTPMeshNetworkPolicy evaluates the convergence preflight and returns
// the desired policy. Policy owners must transfer bootstrap rules before
// applying it and removing their legacy grants.
func PrepareHTTPMeshNetworkPolicy(ctx context.Context, r client.Reader, ns *corev1.Namespace) (*netv1.NetworkPolicy, error) {
	if err := checkEgressReadiness(ctx, r, ns, true); err != nil {
		return nil, err
	}
	return httpMeshPolicyForNamespace(ns), nil
}

func httpMeshPolicyForNamespace(ns *corev1.Namespace) *netv1.NetworkPolicy {
	policy := security.HTTPMeshNetworkPolicy(ns.Name)
	policy.Annotations = map[string]string{
		HTTPMeshNamespaceUIDAnnotation: string(ns.UID),
		httpMeshStagedAnnotation:       "true",
	}
	return &policy
}

// ReconcileHTTPMeshNetworkPolicy replaces namespace-owned HTTP grants after
// the platform has attested to their exact object identities. The first rollout
// deliberately excludes mixed platform namespaces and native dependencies.
func ReconcileHTTPMeshNetworkPolicy(ctx context.Context, c client.Client, r client.Reader, ns *corev1.Namespace) (bool, error) {
	if !eligibleHTTPMeshNamespace(ns) {
		return false, nil
	}
	key := client.ObjectKey{Namespace: ns.Name, Name: security.HTTPMeshNetworkPolicyName}
	var current netv1.NetworkPolicy
	err := r.Get(ctx, key, &current)
	if client.IgnoreNotFound(err) != nil {
		return false, err
	}
	exists := err == nil
	plan, err := httpMeshConvergenceIntent(ctx, r, ns)
	if err != nil {
		return false, err
	}
	if plan == nil {
		if exists && OwnsHTTPMeshNetworkPolicy(&current, ns) {
			if err := checkHTTPMeshStaging(&current); err != nil {
				return true, err
			}
		}
		return false, nil
	}
	if exists && !OwnsHTTPMeshNetworkPolicy(&current, ns) {
		return false, fmt.Errorf("HTTP mesh NetworkPolicy %s is not owned by this namespace reconciliation", key)
	}
	if err := validateEgressReadiness(ctx, r, ns, *plan, true); err != nil {
		return exists, err
	}
	desired := httpMeshPolicyForNamespace(ns)
	var policies netv1.NetworkPolicyList
	if err := r.List(ctx, &policies, client.InNamespace(ns.Name)); err != nil {
		return exists, err
	}
	var retire []netv1.NetworkPolicy
	for _, np := range policies.Items {
		switch {
		case np.Name == key.Name:
		case len(np.Spec.Ingress) == 0 && (security.NetworkPolicyIsolatesEgress(&np) || !security.IsLegacyNamespaceHTTPPolicy(&np)):
			// Preserve egress and independent deny-only policies. Neither grants inbound access.
		case security.IsProjectedHTTPTransport(&np):
			// The projection's own writer validates and retires this leg.
		case security.IsLegacyNamespaceHTTPPolicy(&np) && np.UID != "" && np.ResourceVersion != "" &&
			plan.LegacyHTTPPolicies[np.Name] == (legacyHTTPPolicyRevision{UID: np.UID, ResourceVersion: np.ResourceVersion}):
			if security.NetworkPolicyIsolatesEgress(&np) {
				return exists, fmt.Errorf("NetworkPolicy %s mixes legacy ingress grants with egress; split it before convergence", np.Name)
			}
			retire = append(retire, np)
		default:
			return exists, fmt.Errorf("NetworkPolicy %s has unverified ownership or dependencies", np.Name)
		}
	}
	if !exists {
		if err := c.Create(ctx, desired); err != nil {
			return false, err
		}
		// Observe the replacement on a subsequent read before retiring grants.
		return true, nil
	} else if !apiequality.Semantic.DeepEqual(current.Spec, desired.Spec) {
		current.Spec = desired.Spec
		if err := c.Update(ctx, &current); err != nil {
			return true, err
		}
		return true, nil
	}
	// The API read above establishes the desired object, but does not prove
	// that the CNI has applied the transport policy. Leave the existing
	// namespace policies in place until the platform records that proof.
	if plan.ReplacementPolicyUID == "" {
		return true, checkHTTPMeshStaging(&current)
	}
	if plan.ReplacementPolicyUID != current.UID {
		return true, fmt.Errorf("HTTP mesh NetworkPolicy %s no longer matches the attested UID", key)
	}
	if current.Annotations[httpMeshStagedAnnotation] == "true" {
		delete(current.Annotations, httpMeshStagedAnnotation)
		if err := c.Update(ctx, &current); err != nil {
			return true, err
		}
	}
	for _, np := range retire {
		if err := c.Delete(ctx, &np, client.Preconditions{UID: &np.UID, ResourceVersion: &np.ResourceVersion}); client.IgnoreNotFound(err) != nil {
			return true, err
		}
	}
	return true, nil
}

// Policies predating staged cutover might already have retired the legacy
// writers. Missing evidence on upgrade must not reintroduce their grants.
func checkHTTPMeshStaging(np *netv1.NetworkPolicy) error {
	if np.Annotations[httpMeshStagedAnnotation] != "true" {
		return fmt.Errorf("existing HTTP mesh NetworkPolicy %s/%s requires cutover verification", np.Namespace, np.Name)
	}
	return nil
}
