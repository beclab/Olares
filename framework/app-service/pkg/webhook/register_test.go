package webhook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	admissionregv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/version"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRegistrationTargetsAdmissionAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	kube := fake.NewSimpleClientset()
	kube.Discovery().(*fakediscovery.FakeDiscovery).FakedServerVersion = &version.Info{GitVersion: "v1.30.0"}
	ca := []byte("test shared CA")
	path := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(path, ca, 0600); err != nil {
		t.Fatal(err)
	}
	wh := &Webhook{kubeClient: kube, caFile: path}
	for n := 0; n < 2; n++ {
		if err := wh.Register(ctx); err != nil {
			t.Fatal(err)
		}
	}
	mutating, err := kube.AdmissionregistrationV1().MutatingWebhookConfigurations().List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	validating, err := kube.AdmissionregistrationV1().ValidatingWebhookConfigurations().List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	check := func(c admissionregv1.WebhookClientConfig) {
		t.Helper()
		count++
		if c.Service == nil || c.Service.Name != "app-admission" || c.Service.Namespace != "os-framework" || c.Service.Port == nil || *c.Service.Port != 8433 {
			t.Fatalf("wrong target: %+v", c.Service)
		}
		if !bytes.Equal(c.CABundle, ca) {
			t.Fatal("CA bundle differs from mounted shared CA")
		}
	}
	for _, config := range mutating.Items {
		for _, entry := range config.Webhooks {
			check(entry.ClientConfig)
		}
	}
	for _, config := range validating.Items {
		for _, entry := range config.Webhooks {
			check(entry.ClientConfig)
		}
	}
	if count != 15 {
		t.Fatalf("registered %d webhooks, want 15", count)
	}
}

func TestRegistrationRepairsOnlyManagedDriftAndPreservesPolicy(t *testing.T) {
	ctx := context.Background()
	kube := fake.NewSimpleClientset()
	kube.Discovery().(*fakediscovery.FakeDiscovery).FakedServerVersion = &version.Info{GitVersion: "v1.30.0"}
	path := filepath.Join(t.TempDir(), "ca.crt")
	ca := []byte("current CA")
	if err := os.WriteFile(path, ca, 0600); err != nil {
		t.Fatal(err)
	}
	wh := &Webhook{kubeClient: kube, caFile: path}
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	unrelated := &admissionregv1.MutatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "third-party"}}
	if _, err := kube.AdmissionregistrationV1().MutatingWebhookConfigurations().Create(ctx, unrelated, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	kube.ClearActions()
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	for _, a := range kube.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatalf("unchanged check performed a write: %s %s", a.GetVerb(), a.GetResource().Resource)
		}
	}
	original, err := kube.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(ctx, sandboxWebhookName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	original.Webhooks[0].ClientConfig.Service.Name = "app-service"
	original.Webhooks[0].ClientConfig.CABundle = []byte("old CA")
	policy := admissionregv1.Ignore
	original.Webhooks[0].FailurePolicy = &policy
	if _, err := kube.AdmissionregistrationV1().MutatingWebhookConfigurations().Update(ctx, original, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	kube.ClearActions()
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	updates := 0
	for _, a := range kube.Actions() {
		if a.GetVerb() == "update" {
			updates++
			if a.GetResource().Resource != "mutatingwebhookconfigurations" {
				t.Fatal("unexpected object rewritten")
			}
		}
		if a.GetVerb() == "create" || a.GetVerb() == "delete" {
			t.Fatal("unrelated object modified")
		}
	}
	if updates != 1 {
		t.Fatalf("updated %d objects, want only the drifted object", updates)
	}
	fixed, _ := kube.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(ctx, sandboxWebhookName, metav1.GetOptions{})
	if fixed.Webhooks[0].ClientConfig.Service.Name != "app-admission" || !bytes.Equal(fixed.Webhooks[0].ClientConfig.CABundle, ca) {
		t.Fatal("service/CA drift was not repaired")
	}
	if *fixed.Webhooks[0].FailurePolicy != policy {
		t.Fatal("repair changed existing failurePolicy")
	}
	if err := kube.AdmissionregistrationV1().ValidatingWebhookConfigurations().Delete(ctx, appNsWebhookName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wh.Register(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := kube.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(ctx, appNsWebhookName, metav1.GetOptions{}); err != nil {
		t.Fatal("deleted managed config was not recreated:", err)
	}
}
