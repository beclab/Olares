package webhook

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"reflect"

	admissionregv1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
)

// Retain the old name only to remove configurations left by earlier versions.
const retiredAppNamespaceWebhookName = "appns-validating-webhook"

type registration struct {
	name, path string
	mutating   bool
	apply      func() error
}

func (wh *Webhook) registrations() []registration {
	return []registration{
		{sandboxWebhookName, "/sandbox/inject", true, wh.CreateOrUpdateSandboxMutatingWebhook},
		{tlsReplicaMountWebhookName, "/tls-replica-mount/validate", false, wh.CreateOrUpdateTLSReplicaMountValidatingWebhook},
		{gpuLimitWebhookName, "/gpulimit/inject", true, wh.CreateOrUpdateGpuLimitMutatingWebhook},
		{providerRegistryWebhookName, "/provider-registry/validate", false, wh.CreateOrUpdateProviderRegistryValidatingWebhook},
		{"cron-workflow-webhook", "/workflow/inject", true, wh.CreateOrUpdateCronWorkflowMutatingWebhook},
		{runAsUserWebhookName, "/runasuser/inject", true, wh.CreateOrUpdateRunAsUserMutatingWebhook},
		{cliCredentialWebhookName, "/clicredential/inject", true, wh.CreateOrUpdateCliCredentialMutatingWebhook},
		{appPodLabelWebhookName, "/app-label/inject", true, wh.CreateOrUpdateAppLabelMutatingWebhook},
		{userValidatingWebhookName, "/user/validate", false, wh.CreateOrUpdateUserValidatingWebhook},
		{applicationManagerValidatingWebhookName, "/applicationmanager/validate", false, wh.CreateOrUpdateApplicationManagerValidatingWebhook},
		{argoResourceValidatingWebhookName, "/workflow/validate", false, wh.CreateOrUpdateArgoResourceValidatingWebhook},
		{podArchWebhookName, "/podarch/inject", true, wh.CreateOrUpdatePodArchNodeSelectorMutatingWebhook},
	}
}

// Register creates missing managed configurations, upgrades versioned policies,
// and repairs target/CA drift and outdated rules on the managed User webhook.
// Unchanged configurations and third-party objects are never rewritten.
func (wh *Webhook) Register(ctx context.Context) error {
	clone := *wh
	wh = &clone
	wh.registrationContext = ctx
	ca, err := os.ReadFile(wh.caPath())
	if err != nil {
		return err
	}
	if len(ca) == 0 {
		return fmt.Errorf("empty admission CA bundle")
	}
	if os.Getenv("TRAFFIC_ACCESS_MODE") != "" {
		if err := wh.registerAccess(ctx, ca); err != nil {
			return err
		}
	}
	if err := wh.cleanupRetiredNamespaceWebhook(ctx); err != nil {
		return err
	}

	for _, item := range wh.registrations() {
		err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			needed, err := wh.registrationNeeded(ctx, item, ca)
			if err != nil || !needed {
				return err
			}
			if err := wh.repairRegistration(ctx, item, ca); err != nil {
				return err
			}
			needed, err = wh.registrationNeeded(ctx, item, ca)
			if err != nil {
				return err
			}
			if needed {
				return apierrors.NewConflict(schema.GroupResource{Group: admissionregv1.GroupName, Resource: "webhookconfigurations"}, item.name, fmt.Errorf("registration changed concurrently"))
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("register %s: %w", item.name, err)
		}
	}
	// The fixed-MAC upgrade requires both the version annotation and the full
	// admission policy, even when an earlier rollout already repaired the target.
	if err := wh.CreateOrUpdateMacvlanInitMutatingWebhook(); err != nil {
		return fmt.Errorf("register %s: %w", macvlanInitWebhookName, err)
	}
	if err := wh.CreateOrUpdateMacvlanAnnotationValidatingWebhook(); err != nil {
		return fmt.Errorf("register %s: %w", macvlanAnnotationWebhookName, err)
	}
	// Read before deleting retired objects so steady-state checks perform no writes.
	if _, err := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, evictionWebhookName, metav1.GetOptions{}); err == nil {
		if err := wh.DeleteKubeletEvictionValidatingWebhook(); err != nil {
			return err
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	if _, err := wh.kubeClient.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(ctx, applicationManagerMutatingWebhookName, metav1.GetOptions{}); err == nil {
		if err := wh.DeleteAppManagerMutatingWebhook(); err != nil {
			return err
		}
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (wh *Webhook) registrationNeeded(ctx context.Context, item registration, ca []byte) (bool, error) {
	var configs []admissionregv1.WebhookClientConfig
	if item.mutating {
		current, err := wh.kubeClient.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(ctx, item.name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		for _, entry := range current.Webhooks {
			configs = append(configs, entry.ClientConfig)
		}
	} else {
		current, err := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, item.name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		for _, entry := range current.Webhooks {
			if item.name == userValidatingWebhookName && entry.Name == userValidatingWebhookFullName &&
				!reflect.DeepEqual(entry.Rules, userValidationRules()) {
				return true, nil
			}
			configs = append(configs, entry.ClientConfig)
		}
	}
	if len(configs) == 0 {
		return true, nil
	}
	for _, c := range configs {
		s := c.Service
		if c.URL != nil || s == nil || s.Name != webhookServiceName || s.Namespace != webhookServiceNamespace || s.Port == nil || *s.Port != 8433 || s.Path == nil || *s.Path != "/app-service/v1"+item.path || !bytes.Equal(c.CABundle, ca) {
			return true, nil
		}
	}
	return false, nil
}

// Existing policies, selectors and metadata remain intact. ClientConfig and
// the managed User webhook rules are repaired in place.
func (wh *Webhook) repairRegistration(ctx context.Context, item registration, ca []byte) error {
	port := int32(8433)
	path := "/app-service/v1" + item.path
	desired := admissionregv1.WebhookClientConfig{CABundle: ca, Service: &admissionregv1.ServiceReference{Name: webhookServiceName, Namespace: webhookServiceNamespace, Port: &port, Path: &path}}
	if item.mutating {
		resources := wh.kubeClient.AdmissionregistrationV1().MutatingWebhookConfigurations()
		current, err := resources.Get(ctx, item.name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return item.apply()
		}
		if err != nil {
			return err
		}
		if len(current.Webhooks) == 0 {
			return item.apply()
		}
		for i := range current.Webhooks {
			current.Webhooks[i].ClientConfig = desired
		}
		_, err = resources.Update(ctx, current, metav1.UpdateOptions{})
		return err
	}
	resources := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	current, err := resources.Get(ctx, item.name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return item.apply()
	}
	if err != nil {
		return err
	}
	if len(current.Webhooks) == 0 {
		return item.apply()
	}
	for i := range current.Webhooks {
		current.Webhooks[i].ClientConfig = desired
		if item.name == userValidatingWebhookName && current.Webhooks[i].Name == userValidatingWebhookFullName {
			current.Webhooks[i].Rules = userValidationRules()
		}
	}
	_, err = resources.Update(ctx, current, metav1.UpdateOptions{})
	return err
}

// cleanupRetiredNamespaceWebhook removes only the retired guard. Read first so
// repeated startup registration does not write when the guard is already absent.
func (wh *Webhook) cleanupRetiredNamespaceWebhook(ctx context.Context) error {
	validating := wh.kubeClient.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	if _, err := validating.Get(ctx, retiredAppNamespaceWebhookName, metav1.GetOptions{}); err == nil {
		if err := validating.Delete(ctx, retiredAppNamespaceWebhookName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("remove retired %s: %w", retiredAppNamespaceWebhookName, err)
		}
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("read retired %s: %w", retiredAppNamespaceWebhookName, err)
	}
	return nil
}
