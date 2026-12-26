package webhook

import (
	"bytes"
	"context"
	"fmt"
	"os"

	admissionregv1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
)

type registration struct {
	name, path string
	mutating   bool
	apply      func() error
}

func (wh *Webhook) registrations() []registration {
	return []registration{
		{sandboxWebhookName, "/sandbox/inject", true, wh.CreateOrUpdateSandboxMutatingWebhook},
		{appNsWebhookName, "/appns/validate", false, wh.CreateOrUpdateAppNamespaceValidatingWebhook},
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

func reconcileRegistration(name string, sync func() error) error {
	if err := retry.RetryOnConflict(retry.DefaultBackoff, sync); err != nil {
		return fmt.Errorf("register %s: %w", name, err)
	}
	return nil
}

// Register creates missing configurations, upgrades versioned policies and repairs target/CA drift.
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
	if uid, ok := os.LookupEnv("TRAFFIC_GUARD_UID"); ok {
		if err := wh.registerAccess(ctx, ca, uid); err != nil {
			return err
		}
	}
	// Upgrade the credential guard's rules as well as its client configuration.
	if err := reconcileRegistration(tlsReplicaMountWebhookName, wh.CreateOrUpdateTLSReplicaMountValidatingWebhook); err != nil {
		return err
	}
	for _, item := range wh.registrations() {
		err := reconcileRegistration(item.name, func() error {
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
			return err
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

// Existing policy, rules, selectors and metadata remain intact. Only clientConfig
// is repaired; the full builders are used when a managed object/entry is missing.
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
	}
	_, err = resources.Update(ctx, current, metav1.UpdateOptions{})
	return err
}
