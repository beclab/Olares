package utils

import (
	"io"
	"reflect"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestNetworkBootstrapAPITargets(t *testing.T) {
	service := &corev1.Service{Spec: corev1.ServiceSpec{
		Type:       corev1.ServiceTypeClusterIP,
		ClusterIP:  "10.43.0.1",
		ClusterIPs: []string{"10.43.0.1", "fd00::1"},
		Ports:      []corev1.ServicePort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 443}},
	}}
	endpoints := &corev1.Endpoints{Subsets: []corev1.EndpointSubset{{
		Addresses:         []corev1.EndpointAddress{{IP: "192.0.2.10"}, {IP: "192.0.2.10"}, {IP: "bad"}},
		NotReadyAddresses: []corev1.EndpointAddress{{IP: "192.0.2.11"}},
		Ports:             []corev1.EndpointPort{{Name: "https", Protocol: corev1.ProtocolTCP, Port: 6443}},
	}}}
	targets, err := networkBootstrapAPITargets(service, endpoints)
	want := []map[string]any{
		{"cidr": "10.43.0.1/32", "port": int32(443)},
		{"cidr": "192.0.2.10/32", "port": int32(6443), "controlPlane": true},
		{"cidr": "fd00::1/128", "port": int32(443)},
	}
	if err != nil || !reflect.DeepEqual(targets, want) {
		t.Fatalf("API destinations = %v, %v; want %v", targets, err, want)
	}
	endpoints.Subsets[0].Addresses = nil
	if _, err := networkBootstrapAPITargets(service, endpoints); err == nil {
		t.Fatal("configured certificate Job egress without a ready control plane")
	}
}

func TestAdmissionBootstrapIngressUsesControlPlaneOnly(t *testing.T) {
	chart, err := loader.Load("../../../build/base-package/wizard/config/network-bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	render := func(targets []map[string]any) (string, error) {
		values, err := chartutil.ToRenderValues(chart, map[string]any{"apiTargets": targets}, chartutil.ReleaseOptions{}, nil)
		if err != nil {
			return "", err
		}
		manifests, err := engine.Render(chart, values)
		return manifests[chart.Name()+"/templates/app-admission.yaml"], err
	}
	vip := map[string]any{"cidr": "10.43.0.1/32", "port": 443}
	peer := map[string]any{"cidr": "192.0.2.10/32", "port": 6443, "controlPlane": true}
	manifest, err := render([]map[string]any{vip, peer, peer})
	if err != nil {
		t.Fatal(err)
	}
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	for {
		var policy netv1.NetworkPolicy
		if err := decoder.Decode(&policy); err != nil {
			if err == io.EOF {
				t.Fatal("missing admission ingress policy")
			}
			t.Fatal(err)
		}
		if policy.Name != "olares-bootstrap-app-admission-api-ingress" {
			continue
		}
		rules := policy.Spec.Ingress
		if len(rules) != 1 || len(rules[0].From) != 1 || rules[0].From[0].IPBlock == nil ||
			rules[0].From[0].IPBlock.CIDR != "192.0.2.10/32" || len(rules[0].Ports) != 1 ||
			rules[0].Ports[0].Port == nil || rules[0].Ports[0].Port.IntValue() != 8433 ||
			rules[0].Ports[0].Protocol == nil || *rules[0].Ports[0].Protocol != corev1.ProtocolTCP ||
			policy.Namespace != "os-framework" || policy.Spec.PodSelector.MatchLabels["tier"] != "app-admission" {
			t.Fatalf("unexpected bootstrap webhook policy: %+v", policy)
		}
		break
	}
	if _, err := render([]map[string]any{vip}); err == nil || !strings.Contains(err.Error(), "API server sources must be discovered") {
		t.Fatalf("render accepted an admission ingress without a control-plane source: %v", err)
	}
}
