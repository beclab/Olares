package webhook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/beclab/Olares/framework/app-service/internal/testutil"
	admissionregv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// Verify no-op checks and drift repair against real API defaulting and resource versions.
func TestRegistrationWithAPIServer(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}
	environment := &envtest.Environment{}
	config, err := environment.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := environment.Stop(); err != nil {
			t.Error(err)
		}
	})
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-framework"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	data, err := testutil.Generate("os-framework", "app-admission")
	if err != nil {
		t.Fatal(err)
	}
	ca := data["ca.crt"]
	path := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(path, ca, 0600); err != nil {
		t.Fatal(err)
	}
	wh := &Webhook{kubeClient: kube, caFile: path}
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	resources := kube.AdmissionregistrationV1().MutatingWebhookConfigurations()
	before, err := resources.Get(ctx, sandboxWebhookName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := resources.Get(ctx, sandboxWebhookName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if after.ResourceVersion != before.ResourceVersion {
		t.Fatal("unchanged registration rewrote a defaulted API object")
	}
	policy := admissionregv1.Ignore
	after.Webhooks[0].ClientConfig.Service.Name = "app-service"
	after.Webhooks[0].FailurePolicy = &policy
	if _, err := resources.Update(ctx, after, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	fixed, err := resources.Get(ctx, sandboxWebhookName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if fixed.Webhooks[0].ClientConfig.Service.Name != "app-admission" || !bytes.Equal(fixed.Webhooks[0].ClientConfig.CABundle, ca) || *fixed.Webhooks[0].FailurePolicy != policy {
		t.Fatal("repair lost target, CA or existing policy")
	}
	// Two rolling replicas must safely recreate a deleted managed configuration.
	if err := kube.AdmissionregistrationV1().ValidatingWebhookConfigurations().Delete(ctx, providerRegistryWebhookName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	failures := make(chan error, 2)
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() { defer group.Done(); failures <- wh.Register(ctx) }()
	}
	group.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := kube.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, providerRegistryWebhookName, metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
}
