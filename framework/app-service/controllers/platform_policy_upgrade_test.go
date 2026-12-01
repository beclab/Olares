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
				if err := c.Update(t.Context(), next); err != nil {
					t.Fatal(err)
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

func TestPlatformPolicyInstallManifests(t *testing.T) {
	files := []string{
		"../../headscale/.olares/config/cluster/deploy/headscale.yaml",
		"../../app-gateway/.olares/config/cluster/deploy/app-gateway-mesh-np-os-mesh.yaml",
		"../../app-gateway/.olares/config/cluster/deploy/app-gateway-mesh-np-os-gateway.yaml",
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
	for _, desired := range []*netv1.NetworkPolicy{security.NewAppGatewayMeshNPOsMesh(), security.NewAppGatewayMeshNPOsGateway()} {
		if !apiequality.Semantic.DeepEqual(installed[client.ObjectKeyFromObject(desired)].Spec, desired.Spec) {
			t.Fatalf("bootstrap and controller mesh policies disagree in %s", desired.Namespace)
		}
	}
}
