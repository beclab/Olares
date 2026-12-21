package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Digest binds every UID, not the names alone, across reconciliations.
func (i Instance) Digest() string {
	b, _ := json.Marshal(i)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func platformIdentity(ns, app, sa string) bool {
	return ns == "os-framework" || ns == "os-gateway" ||
		ns == "os-protected" && app == "integration-api" && sa == "integration"
}

var gatewayLabels = labels.Set{
	"gateway.envoyproxy.io/owning-gateway-name":      "app-gateway",
	"gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway",
	"app.kubernetes.io/managed-by":                   "envoy-gateway",
	"app.kubernetes.io/component":                    "proxy",
}

// GatewayDigest lets the Entry writer independently check the controller's
// short-lived grant against the current proxy, namespace and service account.
func GatewayDigest(ctx context.Context, c client.Reader) (string, error) {
	const ns, account = "os-gateway", "app-gateway-proxy"
	var space core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: ns}, &space); err != nil {
		return "", err
	}
	var sa core.ServiceAccount
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: account}, &sa); err != nil {
		return "", err
	}
	var proxies apps.DeploymentList
	if err := c.List(ctx, &proxies, client.InNamespace(ns), client.MatchingLabels(gatewayLabels)); err != nil {
		return "", err
	}
	if space.UID == "" || space.DeletionTimestamp != nil || space.Status.Phase != core.NamespaceActive ||
		sa.UID == "" || sa.DeletionTimestamp != nil || proxies.Continue != "" || len(proxies.Items) != 1 {
		return "", fmt.Errorf("unbound Gateway identity")
	}
	d := &proxies.Items[0]
	t := d.Spec.Template
	if d.UID == "" || d.DeletionTimestamp != nil || t.Spec.HostNetwork || t.Spec.ServiceAccountName != account || t.Annotations["linkerd.io/inject"] != "enabled" {
		return "", fmt.Errorf("unexpected Gateway workload")
	}
	return (Instance{Namespace: ns, NamespaceType: "Platform", NamespaceUID: space.UID, Owner: "platform",
		Application: "app-gateway", Account: account, AccountUID: sa.UID, WorkloadUID: d.UID, InstallationUID: d.UID}).Digest(), nil
}

// Only admitted system policies enter this path. An application
// request cannot select a platform principal through its namespace.
func (r Registry) platformSource(ctx context.Context, ns string, uid types.UID, source SourceSpec) (ReservedWorkload, error) {
	name, sa := source.Application, source.Account
	var none ReservedWorkload
	if !platformIdentity(ns, name, sa) || sa == "default" || sa == "" || name == "" || uid == "" {
		return none, nil
	}
	i := Instance{Namespace: ns, NamespaceUID: uid, NamespaceType: "Platform", Application: name, Account: sa, Owner: "platform"}
	if ns == "os-gateway" {
		// Envoy Gateway chooses the deployment name. Bind the unique managed
		// proxy of the actual app-gateway, never the control plane.
		if name != "app-gateway" || sa != "app-gateway-proxy" {
			return none, nil
		}
		list, err := r.Client.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{LabelSelector: gatewayLabels.String()})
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
		source.Workload = &WorkloadRef{APIVersion: "apps/v1", Kind: "Deployment", Name: name}
	}
	return r.resolveWorkload(ctx, i, name, source.Workload)
}

// The immutable publication is populated only after both ends exist. A
// same-name replacement requires a new system grant.
func (a Authority) sourceDigest(ctx context.Context, r Registry, policy *unstructured.Unstructured) (string, error) {
	source, err := SystemSource(policy)
	if err != nil {
		return "", err
	}
	if source.NamespaceType != "Platform" {
		return "", nil
	}
	ns := source.Namespace
	fence := a.Fences[ns]
	if !fence.Ready || fence.UID == "" {
		return "", fmt.Errorf("source namespace not enrolled")
	}
	w, err := r.ResolveSource(ctx, ns, fence.UID, source)
	if err != nil {
		return "", err
	}
	if !w.Instance.complete() {
		return "", fmt.Errorf("unavailable platform source %s", source.Application)
	}
	return w.Instance.Digest(), nil
}
