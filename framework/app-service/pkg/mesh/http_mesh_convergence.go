package mesh

import (
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	corev1 "k8s.io/api/core/v1"
)

const HTTPMeshNamespaceUIDAnnotation = "traffic.olares.io/http-mesh-namespace-uid"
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
