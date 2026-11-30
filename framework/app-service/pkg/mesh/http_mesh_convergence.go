package mesh

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// PrepareHTTPMeshNetworkPolicy evaluates the convergence preflight and returns
// the desired policy. Policy owners must transfer bootstrap rules before
// applying it and removing their legacy grants.
func PrepareHTTPMeshNetworkPolicy(ctx context.Context, r client.Reader, ns *corev1.Namespace) (*netv1.NetworkPolicy, error) {
	if err := checkEgressReadiness(ctx, r, ns, true); err != nil {
		return nil, err
	}
	var dns corev1.Service
	if err := r.Get(ctx, client.ObjectKey{Namespace: metav1.NamespaceSystem, Name: security.CoreDNSServiceName}, &dns); err != nil {
		return nil, fmt.Errorf("read CoreDNS for HTTP mesh policy: %w", err)
	}
	policy := security.HTTPMeshNetworkPolicy(ns.Name, &dns)
	return &policy, nil
}
