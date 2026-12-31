package projection

import (
	"context"
	"maps"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

// A probe must work before a receiver has a Ready EndpointSlice. Only the
// pinned Helm workload may nominate health paths, never an individual Pod.
func receiverProbes(ctx context.Context, r access.Registry, target access.TargetSpec, receiver access.Receiver) ([]Grant, error) {
	ref := target.Workload
	if receiver.Namespace != "os-framework" || ref == nil || !ref.Static() || ref.Kind != "Deployment" || ref.Name != receiver.Account ||
		!(ref.Name == "authelia-backend" && receiver.TargetPort == 9091 || ref.Name == "device" && receiver.TargetPort == 8080) {
		return nil, nil
	}
	ns := receiver.Namespace
	d, err := r.Client.AppsV1().Deployments(ns).Get(ctx, ref.Name, meta.GetOptions{})
	if access.RetryableAPIError(err) {
		return nil, err
	}
	if err != nil || d.UID == "" || d.UID != receiver.WorkloadUID || d.DeletionTimestamp != nil || !helmOwned(d, ns, ns) ||
		len(receiver.Selector) == 0 || d.Spec.Selector == nil || len(d.Spec.Selector.MatchExpressions) != 0 || !maps.Equal(d.Spec.Selector.MatchLabels, receiver.Selector) {
		return nil, nil
	}
	template := &d.Spec.Template
	if template.Spec.ServiceAccountName != receiver.Account || template.Spec.HostNetwork ||
		template.Annotations["linkerd.io/inject"] != "enabled" || template.Annotations["config.linkerd.io/skip-inbound-ports"] != "" ||
		!labels.SelectorFromSet(receiver.Selector).Matches(labels.Set(template.Labels)) {
		return nil, nil
	}
	sa, err := r.Client.CoreV1().ServiceAccounts(ns).Get(ctx, receiver.Account, meta.GetOptions{})
	if access.RetryableAPIError(err) {
		return nil, err
	}
	if err != nil || sa.UID == "" || sa.UID != receiver.AccountUID || sa.DeletionTimestamp != nil {
		return nil, nil
	}
	l := Listener{Namespace: ns, Workload: d.UID, Port: receiver.TargetPort, Selector: receiver.Selector}
	var grants []Grant
	for _, c := range template.Spec.Containers {
		for _, p := range []*core.Probe{c.StartupProbe, c.LivenessProbe, c.ReadinessProbe} {
			if p == nil || p.HTTPGet == nil {
				continue
			}
			h := p.HTTPGet
			if h.Host != "" || len(h.HTTPHeaders) != 0 || h.Scheme != "" && h.Scheme != core.URISchemeHTTP || h.Path != "/livez" && h.Path != "/readyz" {
				continue
			}
			port, err := access.ContainerPort([]core.Container{c}, h.Port)
			if err == nil && port == l.Port {
				grants = append(grants, Grant{Listener: l, Match: access.HTTPMatch{Method: "GET", Path: h.Path}})
			}
		}
	}
	return grants, nil
}

// Share a route with an existing GET (Device readiness), but keep the
// kubelet network grant independent of application mTLS and its lifecycle.
func (out *Output) addProbes(probes []Grant, cidrs map[string]bool) {
	if len(probes) == 0 || len(cidrs) == 0 {
		return
	}
	if out.startup == nil {
		out.startup = map[string]bool{}
	}
	existing := indexMesh(out.Mesh)
	networks := networksFor(cidrs)
	for _, p := range probes {
		route := p.routeName()
		name := "kubelet-" + route
		if out.startup[name] {
			continue
		}
		out.startup[name], out.startup[route] = true, true
		ns := p.Listener.Namespace
		if existing["HTTPRoute/"+route] == nil {
			parent := object{"group": policyGroup, "kind": "Server", "name": p.Listener.name()}
			match := object{"method": "GET", "path": object{"type": "Exact", "value": p.Match.Path}}
			out.Mesh = append(out.Mesh, resource(gatewayGroup+"/v1", "HTTPRoute", ns, route, object{
				"parentRefs": []any{parent}, "rules": []any{object{"matches": []any{match}}},
			}))
		}
		out.Mesh = append(out.Mesh,
			resource(policyGroup+"/v1alpha1", "NetworkAuthentication", ns, name, object{"networks": networks}),
			routeAuthorization(ns, name, route, "NetworkAuthentication"))
	}
}
