package projection

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const inboundPolicy = "config.linkerd.io/default-inbound-policy"
const entryServer = access.Group + "/application-listener"

// A NetworkPolicy sees the inbound proxy, not the original destination port.
// Keep existing entrance identities on their own listeners and fence the
// sibling ports of a workload before admitting a new caller to that proxy.
type overlay struct {
	listener Listener
	gateway  bool
	probes   []access.HTTPMatch
}

func principal(namespace, account string) object {
	return object{"kind": "ServiceAccount", "namespace": namespace, "name": account}
}

func (i *Installation) protect(l Listener, tpl core.PodTemplateSpec) error {
	if !access.GuardedReceiver(&tpl.ObjectMeta, &tpl.Spec) && (i.owner == "" || tpl.Annotations[access.GatewayEntry] != string(l.Workload)) {
		return fmt.Errorf("unprotected platform workload")
	}
	if slices.ContainsFunc(i.Listeners, func(x Listener) bool { return x.name() == l.name() }) {
		return fmt.Errorf("reserved listener")
	}
	return i.entrances(l, tpl)
}

func (i *Installation) entrances(l Listener, tpl core.PodTemplateSpec) error {
	if i.overlays == nil {
		i.overlays = map[string]overlay{}
	}
	containers := slices.Clone(tpl.Spec.Containers)
	for _, c := range tpl.Spec.InitContainers {
		if c.RestartPolicy != nil && *c.RestartPolicy == core.ContainerRestartPolicyAlways && c.Name != "linkerd-proxy" {
			containers = append(containers, c)
		}
	}
	for _, c := range containers {
		for _, port := range c.Ports {
			if port.Protocol != core.ProtocolTCP || port.ContainerPort == 4143 {
				continue
			}
			sibling := l
			sibling.Port = port.ContainerPort
			// Keep bootstrap listeners under their existing policies.
			if slices.ContainsFunc(i.Listeners, func(x Listener) bool { return x.name() == sibling.name() }) {
				continue
			}
			entry := overlay{listener: sibling}
			if i.owner != "" && tpl.Annotations[access.GatewayEntry] == string(l.Workload) {
				entry.gateway = true
			}
			for _, container := range containers {
				for _, p := range []*core.Probe{container.StartupProbe, container.ReadinessProbe, container.LivenessProbe} {
					if p == nil || p.HTTPGet == nil || p.HTTPGet.Path == "" || p.HTTPGet.Scheme == core.URISchemeHTTPS || p.HTTPGet.Host != "" || len(p.HTTPGet.HTTPHeaders) != 0 {
						continue
					}
					n, e := access.ContainerPort(containers, p.HTTPGet.Port)
					if e == nil && n == sibling.Port {
						entry.probes = append(entry.probes, access.HTTPMatch{Method: "GET", Path: p.HTTPGet.Path})
					}
				}
			}
			if _, exists := i.overlays[sibling.name()]; !exists {
				i.overlays[sibling.name()] = entry
			}
		}
	}
	if _, ok := i.overlays[l.name()]; l.Port != 0 && !ok {
		return fmt.Errorf("no guarded listener")
	}
	return nil
}

func (i *Installation) overlayListeners() {
	for _, key := range slices.Sorted(maps.Keys(i.overlays)) {
		entry := i.overlays[key]
		l := entry.listener
		i.Listeners = append(i.Listeners, l)
		for _, p := range entry.probes {
			i.probes = append(i.probes, Grant{Listener: l, Match: p})
		}
	}
}

// Only the pre-existing trusted caller gets the original entrance. Application
// grants remain attached to individual HTTPRoutes with their own authenticators.
func (i Installation) preserveEntrances(out *Output) {
	if len(i.overlays) == 0 {
		return
	}
	index := indexMesh(out.Mesh)
	for _, key := range slices.Sorted(maps.Keys(i.overlays)) {
		entry := i.overlays[key]
		server := index["Server/"+key]
		if server == nil {
			continue
		}
		server.SetAnnotations(map[string]string{entryServer: "true"})
		if !entry.gateway {
			continue
		}
		name := "entry-" + key
		ns := entry.listener.Namespace
		target := object{"group": policyGroup, "kind": "Server", "name": key}
		authn := resource(policyGroup+"/v1alpha1", "MeshTLSAuthentication", ns, name, object{"identityRefs": []any{principal("os-gateway", "app-gateway-proxy")}})
		authz := resource(policyGroup+"/v1alpha1", "AuthorizationPolicy", ns, name, object{"targetRef": target,
			"requiredAuthenticationRefs": []any{object{"group": policyGroup, "kind": "MeshTLSAuthentication", "name": name}}})
		out.Mesh = append(out.Mesh, authn, authz)
		match := object{"path": object{"type": "PathPrefix", "value": "/"}}
		out.Mesh = append(out.Mesh, resource(gatewayGroup+"/v1", "HTTPRoute", ns, name, object{"parentRefs": []any{target}, "rules": []any{object{"matches": []any{match}}}}))
	}
}

// A pre-release Files chart created extra deny Servers. Retire only those
// marked entries once the framework's internal listener is present again.
func retiredFilesEntry(old, internal *unstructured.Unstructured) bool {
	if old.GetNamespace() != "os-framework" || old.GetDeletionTimestamp() != nil {
		return false
	}
	files := func(server *unstructured.Unstructured) bool {
		selector, _, _ := unstructured.NestedMap(server.Object, "spec", "podSelector")
		return value(server, "spec", "accessPolicy") == "deny" && reflect.DeepEqual(selector, object{"matchLabels": object{"app": "files"}})
	}
	port, _, _ := unstructured.NestedInt64(internal.Object, "spec", "port")
	if port != 8081 || !files(internal) || !files(old) {
		return false
	}
	port, _, _ = unstructured.NestedInt64(old.Object, "spec", "port")
	return port == 80 || port == 445 || port == 8189 || port == 8190 || port == 8192
}
