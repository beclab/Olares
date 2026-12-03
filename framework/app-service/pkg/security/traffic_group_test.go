package security

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestInferTrafficGroup(t *testing.T) {
	cases := map[string]string{
		"os-mesh":           TrafficGroupMesh,
		"os-app-access":     TrafficGroupMesh,
		"os-gateway":        TrafficGroupGateway,
		"os-network":        TrafficGroupL4,
		"os-platform":       TrafficGroupOSSystem,
		"os-framework":      TrafficGroupOSFramework,
		"user-space-alice":  TrafficGroupUserSpace,
		"user-system-alice": TrafficGroupUserSpace,
		"wordpress-alice":   TrafficGroupApp,
	}
	for ns, want := range cases {
		if got := InferTrafficGroup(ns); got != want {
			t.Fatalf("%s: got %s want %s", ns, got, want)
		}
	}
}

func TestLabelNamespaceTrafficGroupIdempotent(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-gateway"}}
	if !LabelNamespaceTrafficGroup(ns) || LabelNamespaceTrafficGroup(ns) {
		t.Fatal("expected only the first call to change the group")
	}
	if ns.Labels[TrafficGroupLabel] != TrafficGroupGateway {
		t.Fatalf("label=%v", ns.Labels)
	}
}

func TestBuildTrafficGroupIsolationBundleSafe(t *testing.T) {
	for _, ns := range []string{"os-gateway", "wordpress-alice", "user-space-bob"} {
		bundle := BuildTrafficGroupIsolationBundle(ns)
		if len(bundle) == 0 || bundle[0].Name != "olares-traffic-group-default-deny" || len(bundle[0].Spec.Ingress) != 0 {
			t.Fatalf("%s: missing default deny", ns)
		}
		if ns == "os-gateway" {
			if len(bundle) != 2 || bundle[1].Name != "olares-traffic-group-from-l4" || len(bundle[1].Spec.Ingress[0].From) != 1 || len(bundle[1].Spec.Ingress[0].Ports) != 2 {
				t.Fatal("gateway must allow only its explicit L4 listeners")
			}
		} else if len(bundle) != 1 {
			t.Fatalf("%s: unexpected default inbound grant", ns)
		}
	}
}
