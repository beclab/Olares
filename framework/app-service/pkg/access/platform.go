package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// Digest binds every UID, not the names alone, across reconciliations.
func (i Instance) Digest() string {
	b, _ := json.Marshal(i)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func platformNamespace(name string) bool {
	return name == "os-framework" || name == "os-gateway"
}

// Only administrator-published system policies enter this path. An application
// request cannot select a platform principal through its namespace.
func (r Registry) platformSource(ctx context.Context, ns string, uid types.UID, name, sa string) (ReservedWorkload, error) {
	var none ReservedWorkload
	if !platformNamespace(ns) || sa == "default" || sa == "" || name == "" || uid == "" {
		return none, nil
	}
	i := Instance{Namespace: ns, NamespaceUID: uid, NamespaceType: "Platform", Application: name, Account: sa, Owner: "platform"}
	if ns == "os-gateway" {
		// Envoy Gateway chooses the deployment name. Bind the unique managed
		// proxy of the actual app-gateway, never the control plane.
		if name != "app-gateway" || sa != "app-gateway-proxy" {
			return none, nil
		}
		list, err := r.Client.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{LabelSelector: "gateway.envoyproxy.io/owning-gateway-name=app-gateway,gateway.envoyproxy.io/owning-gateway-namespace=os-gateway,app.kubernetes.io/managed-by=envoy-gateway,app.kubernetes.io/component=proxy"})
		if err != nil {
			return none, err
		}
		if list.Continue != "" || list.ResourceVersion == "" {
			return none, fmt.Errorf("incomplete gateway deployment list")
		}
		if len(list.Items) != 1 {
			return none, nil
		}
		d := &list.Items[0]
		if d.UID == "" || d.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
			return none, nil
		}
		name, i.WorkloadUID = d.Name, d.UID
	}
	return r.workload(ctx, i, name)
}

// The immutable publication is populated only after both ends exist. A
// same-name replacement requires a new system grant.
func (a Authority) sourceDigest(ctx context.Context, r Registry, policy *unstructured.Unstructured) (string, error) {
	source, _, _ := unstructured.NestedStringMap(policy.Object, "spec", "system", "source")
	if source["namespaceType"] != "Platform" {
		return "", nil
	}
	ns := source["namespace"]
	fence := a.Fences[ns]
	if !fence.Ready || fence.UID == "" {
		return "", fmt.Errorf("source namespace not enrolled")
	}
	w, err := r.Source(ctx, ns, fence.UID, source)
	if err != nil {
		return "", err
	}
	if !w.Instance.complete() {
		return "", fmt.Errorf("unavailable platform source %s", source["application"])
	}
	return w.Instance.Digest(), nil
}
