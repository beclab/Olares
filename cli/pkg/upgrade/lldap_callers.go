package upgrade

import (
	"context"
	"fmt"

	"github.com/beclab/Olares/cli/pkg/common"
	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// The system readiness check runs before device import. Recheck the directory
// writer and the configurable verification clients immediately before cutover.
// A ready old deployment may still point at LLDAP.
func checkLLDAPCallers(ctx context.Context, kube kubernetes.Interface) error {
	apps := kube.AppsV1()
	app, err := apps.StatefulSets(common.NamespaceOsFramework).Get(ctx, systemcomponents.AppServiceName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read app-service: %w", err)
	}
	if app.DeletionTimestamp != nil || app.Spec.Template.Spec.ServiceAccountName != "app-service" {
		return fmt.Errorf("waiting for the dedicated app-service identity")
	}
	if err := systemcomponents.AssertStatefulSetReady(app); err != nil {
		return fmt.Errorf("app-service: %w", err)
	}
	for _, target := range []struct{ ns, deployment, container, key string }{
		{common.NamespaceOsNetwork, "headscale", "headscale-api-wrapper", "TOKEN_VERIFY_URL"},
		{common.NamespaceOsPlatform, "zot", "zauth", "ZAUTH_SESSION_VERIFY_URL"},
	} {
		d, err := apps.Deployments(target.ns).Get(ctx, target.deployment, metav1.GetOptions{})
		if apierrors.IsNotFound(err) && target.deployment == "zot" {
			// An installation without a registry has no zauth caller.
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", target.deployment, err)
		}
		if !deploymentReady(d) {
			return fmt.Errorf("waiting for %s rollout", target.deployment)
		}
		if err := checkTokenVerifier(d.Spec.Template.Spec.Containers, target.container, target.key); err != nil {
			return err
		}
	}
	return nil
}

func checkTokenVerifier(containers []corev1.Container, name, key string) error {
	for _, c := range containers {
		if c.Name != name {
			continue
		}
		// The Vault-only wrapper uses Authelia /api/state. Its legacy mode
		// defaults to LLDAP if TOKEN_VERIFY_URL is missing.
		required := name != "headscale-api-wrapper"
		found := false
		for _, e := range c.Env {
			switch e.Name {
			case "HEADSCALE_LEGACY_API":
				required = required || e.ValueFrom != nil || e.Value == "true"
			case key:
				if found || e.ValueFrom != nil || e.Value != "http://authelia-backend.os-framework.svc.cluster.local:9091/auth/token/verify" {
					return fmt.Errorf("expected %s on %s to point to Authelia", key, name)
				}
				found = true
			}
		}
		if required && !found {
			return fmt.Errorf("missing %s on %s", key, name)
		}
		return nil
	}
	return fmt.Errorf("missing verification client %s", name)
}
