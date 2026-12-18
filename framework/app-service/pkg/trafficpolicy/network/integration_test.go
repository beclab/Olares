package network

import (
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func TestIntegrationMeshIngress(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	ns := &core.Namespace{
		ObjectMeta: meta.ObjectMeta{Name: "os-protected", UID: "protected"},
		Status:     core.NamespaceStatus{Phase: core.NamespaceActive},
	}
	matches := func(selector *meta.LabelSelector, values labels.Set) bool {
		if selector == nil {
			return false
		}
		s, err := meta.LabelSelectorAsSelector(selector)
		if err != nil {
			t.Fatal(err)
		}
		return s.Matches(values)
	}
	const mesh = "linkerd.io/control-plane-ns"
	for _, isolate := range []bool{false, true, false} {
		policies, err := c.Compile(Inputs{Namespace: ns, Isolate: isolate})
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			ns    string
			pod   labels.Set
			allow bool
		}{
			{"os-framework", labels.Set{"tier": "backup", mesh: "os-mesh"}, true},
			{"os-framework", labels.Set{"app": "files", mesh: "os-mesh"}, true},
			{"user-space-alice", labels.Set{"tier": "bfl", mesh: "os-mesh"}, true},
			{"user-space-alice", labels.Set{"tier": "backup", mesh: "os-mesh"}, false},
			{"os-framework", labels.Set{"tier": "backup"}, false},
			{"os-framework", labels.Set{mesh: "os-mesh"}, false},
		} {
			source := labels.Set{core.LabelMetadataName: tc.ns}
			if tc.ns == "user-space-alice" {
				source["bytetrade.io/ns-type"] = "user-space"
			}
			allowed := false
			for _, p := range policies {
				if !matches(&p.Spec.PodSelector, labels.Set{"app": "integration-api", mesh: "os-mesh"}) {
					continue
				}
				for _, rule := range p.Spec.Ingress {
					if len(rule.Ports) != 1 || rule.Ports[0].Port == nil || rule.Ports[0].Port.IntVal != 4143 || rule.Ports[0].EndPort != nil || rule.Ports[0].Protocol == nil || *rule.Ports[0].Protocol != core.ProtocolTCP {
						t.Fatalf("%s admits a non-mesh port", p.Name)
					}
					for _, peer := range rule.From {
						if peer.NamespaceSelector == nil || peer.PodSelector == nil {
							t.Fatalf("incomplete peer in %s", p.Name)
						}
						allowed = allowed || matches(peer.NamespaceSelector, source) && matches(peer.PodSelector, tc.pod)
					}
				}
			}
			if allowed != (tc.allow && !isolate) {
				t.Errorf("isolate=%v, source %s/%v, allowed=%v", isolate, tc.ns, tc.pod, allowed)
			}
		}
	}
}
