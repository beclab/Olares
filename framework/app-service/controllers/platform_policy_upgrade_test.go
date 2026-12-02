package controllers

import (
	"os"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/security"
	netv1 "k8s.io/api/networking/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

func TestPlatformPolicyUpgrade(t *testing.T) {
	for ns, upgrades := range platformPolicyUpgrades {
		for _, migration := range upgrades {
			t.Run(ns+"/"+migration.old, func(t *testing.T) {
				old := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{
					Name: migration.old, Namespace: ns, UID: "original",
					Labels: map[string]string{security.RouteControlComponentLabel: migration.component, security.RouteControlManagedByLabel: "app-service"},
				}}
				c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(old).Build()
				run := func(wantOld bool) {
					t.Helper()
					if err := retirePlatformPolicies(t.Context(), c, c, ns); err != nil {
						t.Fatal(err)
					}
					err := c.Get(t.Context(), client.ObjectKeyFromObject(old), &netv1.NetworkPolicy{})
					if wantOld && err != nil || !wantOld && !apierrors.IsNotFound(err) {
						t.Fatalf("want old policy present=%v, get returned %v", wantOld, err)
					}
				}
				run(true)
				next := old.DeepCopy()
				next.Name, next.UID, next.ResourceVersion = migration.replacement, "new", ""
				next.Spec.PodSelector.MatchLabels = map[string]string{"app": "unrelated"}
				if err := c.Create(t.Context(), next); err != nil {
					t.Fatal(err)
				}
				run(true)
				next.Spec = old.Spec
				next.Labels[security.RouteControlManagedByLabel] = "foreign"
				if err := c.Update(t.Context(), next); err != nil {
					t.Fatal(err)
				}
				run(true)
				next.Labels[security.RouteControlManagedByLabel] = "app-service"
				var desired *netv1.NetworkPolicy
				switch migration.replacement {
				case security.AppGatewayMeshCallerNPName:
					desired = security.NewAppGatewayMeshNPOsGateway()
				case security.LinkerdIdentityIngressNPName:
					desired = security.LinkerdBootstrapIngressPolicies()[0]
				}
				if desired != nil {
					// Matching the old, unrestricted spec must not authorize retirement.
					if err := c.Update(t.Context(), next); err != nil {
						t.Fatal(err)
					}
					run(true)
					next.Labels, next.Spec = desired.Labels, desired.Spec
					markHelmBootstrapPolicy(next)
				}
				if err := c.Update(t.Context(), next); err != nil {
					t.Fatal(err)
				}
				if migration.replacement == security.LinkerdIdentityIngressNPName {
					run(true)
					discovery := security.LinkerdBootstrapIngressPolicies()[1]
					discovery.UID = "discovery"
					markHelmBootstrapPolicy(discovery)
					if err := c.Create(t.Context(), discovery); err != nil {
						t.Fatal(err)
					}
				}
				run(false)
				run(false)
				if err := c.Get(t.Context(), client.ObjectKeyFromObject(next), &netv1.NetworkPolicy{}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func markHelmBootstrapPolicy(np *netv1.NetworkPolicy) {
	np.Labels[security.RouteControlManagedByLabel] = "Helm"
	np.Annotations = map[string]string{
		"meta.helm.sh/release-name":      "olares-network-bootstrap",
		"meta.helm.sh/release-namespace": security.MeshControlPlaneNamespace,
	}
}

func TestRetireLegacySharedControlPlaneGrant(t *testing.T) {
	for _, managed := range []bool{false, true} {
		old := &netv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name: security.SharedLinkerdMeshIngressNPName, Namespace: "example-shared", UID: "original",
			},
			Spec: netv1.NetworkPolicySpec{Ingress: []netv1.NetworkPolicyIngressRule{{}}},
		}
		if managed {
			old.Labels = map[string]string{
				security.RouteControlManagedByLabel: security.RouteControlManagedByValue,
				security.RouteControlComponentLabel: security.RouteControlComponentValue,
			}
		}
		c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(old).Build()
		for range 2 {
			if err := retirePlatformPolicies(t.Context(), c, c, old.Namespace); err != nil {
				t.Fatal(err)
			}
			err := c.Get(t.Context(), client.ObjectKeyFromObject(old), &netv1.NetworkPolicy{})
			if managed && !apierrors.IsNotFound(err) || !managed && err != nil {
				t.Fatalf("managed=%v, unexpected policy lookup: %v", managed, err)
			}
		}
	}
}

func TestPlatformPolicyInstallManifests(t *testing.T) {
	files := []string{
		"../../headscale/.olares/config/cluster/deploy/headscale.yaml",
		"../../../build/base-package/wizard/config/network-bootstrap/templates/linkerd-identity.yaml",
		"../../../build/base-package/wizard/config/network-bootstrap/templates/linkerd-discovery.yaml",
		"../../../build/base-package/wizard/config/network-bootstrap/templates/gateway-callers.yaml",
		"../../../build/base-package/wizard/config/network-bootstrap/templates/gateway-egress.yaml",
		"../../app-gateway/.olares/config/cluster/deploy/app-gateway-jwks-egress.yaml",
	}
	installed := map[client.ObjectKey]netv1.NetworkPolicy{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, doc := range strings.Split(string(raw), "\n---\n") {
			if !strings.Contains(doc, "\nkind: NetworkPolicy\n") {
				continue
			}
			var policy netv1.NetworkPolicy
			if err := yaml.UnmarshalStrict([]byte(doc), &policy); err != nil {
				t.Fatal(err)
			}
			installed[client.ObjectKeyFromObject(&policy)] = policy
		}
	}
	for namespace, migrations := range platformPolicyUpgrades {
		for _, migration := range migrations {
			if _, found := installed[client.ObjectKey{Namespace: namespace, Name: migration.old}]; found {
				t.Fatalf("install manifest creates retired policy %s/%s", namespace, migration.old)
			}
			if migration.component == security.CallerJWTComponentValue || migration.old == "app-gateway-incluster-caller-ingress-np" {
				continue
			}
			key := client.ObjectKey{Namespace: namespace, Name: migration.replacement}
			if _, found := installed[key]; !found {
				t.Fatalf("missing bootstrap policy %s", key)
			}
		}
	}
	for _, desired := range append(security.LinkerdBootstrapIngressPolicies(), security.NewAppGatewayMeshNPOsGateway()) {
		if !apiequality.Semantic.DeepEqual(installed[client.ObjectKeyFromObject(desired)].Spec, desired.Spec) {
			t.Fatalf("bootstrap and controller mesh policies disagree in %s", desired.Namespace)
		}
	}
	bootstrap := installed[client.ObjectKey{Namespace: "os-gateway", Name: "olares-platform-gateway-bootstrap-egress"}]
	if !apiequality.Semantic.DeepEqual(bootstrap.Spec, netv1.NetworkPolicySpec{
		PodSelector: security.NewAppGatewayMeshNPOsGateway().Spec.PodSelector,
		PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeEgress},
		Egress:      security.GatewayBootstrapEgressRules(nil, nil),
	}) {
		t.Fatalf("Gateway cold-start egress is missing or differs from the route controller: %+v", bootstrap.Spec)
	}
}
