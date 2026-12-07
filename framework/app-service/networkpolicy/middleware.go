package networkpolicy

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// MiddlewareCaller is a native client of a verified platform Service. Flow
// identifies the same caller in the older per-workload egress inventory.
type MiddlewareCaller struct {
	Flow, Namespace, Label, Value string
}

type MiddlewareService struct {
	Policy, Service  string
	Port, TargetPort int32
	NamedTarget      string
	Callers          []MiddlewareCaller
}

// MiddlewareServices returns the native callers shared with the egress inventory.
func MiddlewareServices() []MiddlewareService {
	return []MiddlewareService{
		{Policy: "allow-nats-tcp-4222", Service: "nats", Port: 4222, TargetPort: 4222, NamedTarget: "nats",
			Callers: []MiddlewareCaller{
				{"app-service-nats", "os-framework", "tier", "app-service"},
				{"backup-nats", "os-framework", "tier", "backup"},
				{"authelia-nats", "os-framework", "app", "authelia-backend"},
				{"lldap-nats", "os-platform", "app", "lldap"},
				{"vault-nats", "os-framework", "app", "vault-server"},
			}},
		{Policy: "allow-citus-tcp-5432", Service: "citus-headless", Port: 5432, TargetPort: 5432,
			Callers: []MiddlewareCaller{
				{"lldap-citus", "os-platform", "app", "lldap"},
				{"authelia-citus", "os-framework", "app", "authelia-backend"},
				{"infisical-citus", "os-protected", "app", "infisical"},
				{"vault-citus", "os-framework", "app", "vault-server"},
			}},
		{Policy: "allow-kvrocks-tcp-6666", Service: "redis-cluster-proxy", Port: 6379, TargetPort: 6666,
			Callers: []MiddlewareCaller{
				{"infisical-kvrocks", "os-protected", "app", "infisical"},
				{"fsnotify-kvrocks", "os-platform", "app", "jfsnotify-proxy"},
				{"fsnotify-daemon-kvrocks", "os-platform", "app", "jfsnotify-daemon"},
				{"files-kvrocks", "os-framework", "app", "files"},
			}},
	}
}

// Index only the exact old contracts. A name shared with a chart or another
// writer confers no authority to remove that object.
var middlewareReplacements = func() map[string]string {
	m := map[string]string{
		"transport-olares-platform-builtin-citus-ingress":         "allow-citus-tcp-5432",
		"transport-olares-platform-tapr-citus-ingress":            "allow-citus-tcp-5432",
		"transport-olares-platform-builtin-nats-ingress":          "allow-nats-tcp-4222",
		"transport-olares-platform-tapr-nats-ingress":             "allow-nats-tcp-4222",
		"transport-olares-platform-builtin-kvrocks-ingress":       "allow-kvrocks-tcp-6666",
		"transport-olares-platform-tapr-kvrocks-ingress":          "allow-kvrocks-tcp-6666",
		"transport-olares-platform-frontend-citus-ingress":        "allow-citus-coordinator-tcp-5432",
		"transport-olares-platform-systemserver-citus-ingress":    "allow-citus-coordinator-tcp-5432",
		"transport-olares-platform-vault-citus-bootstrap-ingress": "allow-citus-coordinator-tcp-5432",
		"transport-olares-platform-argo-citus-ingress":            "allow-citus-coordinator-tcp-5432",
	}
	for _, b := range MiddlewareServices() {
		for _, c := range b.Callers {
			m["olares-platform-"+c.Flow+"-ingress"] = b.Policy
		}
	}
	return m
}()

func IsRetiredMiddlewareName(name string) bool {
	return middlewareReplacements[name] != ""
}

// SupersededMiddlewareIngress is shared by the writer and the install gate.
func SupersededMiddlewareIngress(p *netv1.NetworkPolicy) string {
	name := middlewareReplacements[p.Name]
	if name == "" || p.Namespace != "os-platform" || len(p.OwnerReferences) != 0 ||
		p.Annotations["meta.helm.sh/release-name"] != "" || p.Annotations["helm.sh/hook"] != "" ||
		len(p.Spec.Egress) != 0 || !slices.Equal(p.Spec.PolicyTypes, []netv1.PolicyType{netv1.PolicyTypeIngress}) {
		return ""
	}
	if strings.HasPrefix(p.Name, Prefix) {
		if p.Labels[OwnerLabel] != Owner {
			return ""
		}
	} else if p.Labels[OwnerLabel] != "app-service" || p.Labels["app.kubernetes.io/name"] != "traffic-group" {
		return ""
	}
	return Prefix + name
}

// MiddlewareIngress builds one policy per receiver and port. Fixed bootstrap
// peers remain usable without a Service. Only verified Services add callers.
func MiddlewareIngress(namespace string, get func(name string) (*core.Service, error)) ([]netv1.NetworkPolicy, error) {
	if namespace != "os-platform" {
		return nil, nil
	}
	backends := MiddlewareServices()
	var policies []netv1.NetworkPolicy
	for _, fixed := range catalog["middleware-native"] {
		p := fixed.DeepCopy()
		for _, backend := range backends {
			if backend.Policy != p.Name {
				continue
			}
			svc, err := get(backend.Service)
			if err != nil && !apierrors.IsNotFound(err) {
				return nil, fmt.Errorf("read middleware Service %s/%s: %w", namespace, backend.Service, err)
			}
			if err == nil && backend.matches(svc, p.Spec.PodSelector.MatchLabels) {
				for _, caller := range backend.Callers {
					from := namespacedPeer(caller.Namespace, map[string]string{caller.Label: caller.Value})
					p.Spec.Ingress[0].From = append(p.Spec.Ingress[0].From, from)
				}
			}
		}
		policies = append(policies, *p)
	}
	return policies, nil
}

func (b MiddlewareService) matches(svc *core.Service, selector map[string]string) bool {
	if svc == nil || svc.Namespace != "os-platform" || svc.Name != b.Service || svc.DeletionTimestamp != nil ||
		svc.Spec.Type != core.ServiceTypeClusterIP || !maps.Equal(svc.Spec.Selector, selector) {
		return false
	}
	for _, port := range svc.Spec.Ports {
		if port.Port == b.Port && port.Protocol == core.ProtocolTCP && MatchesTargetPort(port.TargetPort, b.Port, b.TargetPort, b.NamedTarget) {
			return true
		}
	}
	return false
}

// MatchesTargetPort accepts an omitted Kubernetes targetPort as the Service port.
func MatchesTargetPort(target intstr.IntOrString, port, want int32, name string) bool {
	switch target.Type {
	case intstr.Int:
		return target.IntVal == want || target.IntVal == 0 && port == want
	case intstr.String:
		return name != "" && target.StrVal == name
	}
	return false
}
