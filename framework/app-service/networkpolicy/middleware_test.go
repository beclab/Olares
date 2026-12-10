package networkpolicy

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestMiddlewareServiceGrantLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, policy        string
		selector            map[string]string
		servicePort, target int32
		callers             []string
	}{
		{"nats", "allow-nats-tcp-4222", map[string]string{"app.kubernetes.io/name": "nats", "app.kubernetes.io/instance": "nats", "app.kubernetes.io/component": "nats"}, 4222, 4222, []string{"os-framework/tier=app-service", "os-framework/tier=backup", "os-framework/app=authelia-backend", "os-platform/app=lldap", "os-framework/app=vault-server"}},
		{"redis-cluster-proxy", "allow-kvrocks-tcp-6666", map[string]string{"app": "kvrocks", "app.kubernetes.io/name": "kvrocks"}, 6379, 6666, []string{"os-protected/app=infisical", "os-platform/app=jfsnotify-proxy", "os-platform/app=jfsnotify-daemon", "os-framework/app=files"}},
		{"citus-headless", "allow-citus-tcp-5432", map[string]string{"app": "citus", "app.kubernetes.io/name": "citus"}, 5432, 5432, []string{"os-platform/app=lldap", "os-framework/app=authelia-backend", "os-protected/app=infisical", "os-framework/app=vault-server"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := &core.Service{ObjectMeta: meta.ObjectMeta{Name: tc.name, Namespace: "os-platform"}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: maps.Clone(tc.selector), Ports: []core.ServicePort{{Port: tc.servicePort, Protocol: core.ProtocolTCP, TargetPort: intstr.FromInt32(tc.target)}}}}
			read := func(svc *core.Service) []netv1.NetworkPolicyPeer {
				t.Helper()
				policies, err := MiddlewareIngress("os-platform", func(name string) (*core.Service, error) {
					if name == tc.name && svc != nil {
						return svc, nil
					}
					return nil, apierrors.NewNotFound(core.Resource("services"), name)
				})
				if err != nil || len(policies) != 4 {
					t.Fatalf("receiver count %d, error %v", len(policies), err)
				}
				for _, p := range policies {
					if p.Name != tc.policy {
						continue
					}
					if !maps.Equal(p.Spec.PodSelector.MatchLabels, tc.selector) || len(p.Spec.PodSelector.MatchExpressions) != 0 || !slices.Equal(p.Spec.PolicyTypes, []netv1.PolicyType{netv1.PolicyTypeIngress}) || len(p.Spec.Ingress) != 1 {
						t.Fatal(p.Spec)
					}
					r := p.Spec.Ingress[0]
					if len(r.Ports) != 1 || *r.Ports[0].Protocol != core.ProtocolTCP || *r.Ports[0].Port != intstr.FromInt32(tc.target) || r.Ports[0].EndPort != nil {
						t.Fatal(r.Ports)
					}
					return r.From
				}
				t.Fatalf("missing %s", tc.policy)
				return nil
			}
			fixed := read(nil)
			// Evaluate the actual selectors, including In expressions, so a caller
			// left in the fixed allowlist would still fail the withdrawal test.
			check := func(svc *core.Service, active bool) {
				t.Helper()
				peers := read(svc)
				wantLen := len(fixed)
				if active {
					wantLen += len(tc.callers)
				}
				if len(peers) != wantLen {
					t.Fatalf("got %d callers, want %d", len(peers), wantLen)
				}
				for _, caller := range tc.callers {
					ns, pod, _ := strings.Cut(caller, "/")
					key, value, _ := strings.Cut(pod, "=")
					for _, from := range []string{ns, "user-space-other"} {
						matches := 0
						for _, p := range peers {
							pods, err := meta.LabelSelectorAsSelector(p.PodSelector)
							if err != nil {
								t.Fatal(err)
							}
							sameNS := from == "os-platform"
							if p.NamespaceSelector != nil {
								nss, err := meta.LabelSelectorAsSelector(p.NamespaceSelector)
								if err != nil {
									t.Fatal(err)
								}
								sameNS = nss.Matches(labels.Set{core.LabelMetadataName: from})
							}
							if sameNS && pods.Matches(labels.Set{key: value}) {
								matches++
							}
						}
						want := 0
						if active && from == ns {
							want = 1
						}
						if matches != want {
							t.Fatalf("%s/%s matched %d rules, want %d", from, pod, matches, want)
						}
					}
				}
			}
			check(base, true)
			for _, change := range []func(*core.Service){
				func(s *core.Service) { s.Spec.Selector["unexpected"] = "label" },
				func(s *core.Service) { s.Spec.Type = core.ServiceTypeExternalName },
				func(s *core.Service) { s.Spec.Ports[0].TargetPort = intstr.FromInt32(9999) },
				func(s *core.Service) { s.Spec.Ports[0].Port++ },
				func(s *core.Service) { s.Spec.Ports[0].Protocol = core.ProtocolUDP },
				func(s *core.Service) { now := meta.Now(); s.DeletionTimestamp = &now },
				func(s *core.Service) { s.Namespace = "other" },
				func(s *core.Service) { s.Name = "other" },
			} {
				s := base.DeepCopy()
				change(s)
				check(s, false)
			}
			s := base.DeepCopy()
			s.Spec.Ports[0].TargetPort = intstr.IntOrString{}
			check(s, tc.target == tc.servicePort)
			s.Spec.Ports[0].TargetPort = intstr.FromString("nats")
			check(s, tc.name == "nats")
			check(nil, false)
			check(base, true)
		})
	}
	offline := errors.New("reader offline")
	got, err := MiddlewareIngress("os-platform", func(string) (*core.Service, error) { return nil, offline })
	if !errors.Is(err, offline) || got != nil {
		t.Fatalf("partial policy set on read failure: %v %v", got, err)
	}
	if got, err := MiddlewareIngress("os-gpu", func(string) (*core.Service, error) { t.Fatal("unexpected Service read"); return nil, nil }); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestSupersededMiddlewareRequiresExactOwnerAndScope(t *testing.T) {
	for _, name := range []string{"transport-olares-platform-builtin-nats-ingress", "olares-platform-authelia-nats-ingress"} {
		p := &netv1.NetworkPolicy{
			ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "os-platform", Labels: map[string]string{OwnerLabel: Owner}},
			Spec:       netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress}},
		}
		if !strings.HasPrefix(name, Prefix) {
			p.Labels = map[string]string{OwnerLabel: "app-service", "app.kubernetes.io/name": "traffic-group"}
		}
		if !IsRetiredMiddlewareName(name) || SupersededMiddlewareIngress(p) != "transport-allow-nats-tcp-4222" {
			t.Fatal(name)
		}
		for _, change := range []func(*netv1.NetworkPolicy){
			func(p *netv1.NetworkPolicy) { p.Name = "custom" },
			func(p *netv1.NetworkPolicy) { p.Namespace = "os-framework" },
			func(p *netv1.NetworkPolicy) { p.Labels[OwnerLabel] = "other" },
			func(p *netv1.NetworkPolicy) { p.OwnerReferences = []meta.OwnerReference{{Name: "service"}} },
			func(p *netv1.NetworkPolicy) { p.Annotations = map[string]string{"helm.sh/hook": "pre-install"} },
			func(p *netv1.NetworkPolicy) { p.Spec.PolicyTypes = append(p.Spec.PolicyTypes, netv1.PolicyTypeEgress) },
		} {
			other := p.DeepCopy()
			change(other)
			if SupersededMiddlewareIngress(other) != "" {
				t.Fatal("foreign policy marked for removal", other)
			}
		}
	}
	if MatchesTargetPort(intstr.IntOrString{Type: 8}, 4222, 4222, "nats") {
		t.Fatal("unknown targetPort type allowed")
	}
}
