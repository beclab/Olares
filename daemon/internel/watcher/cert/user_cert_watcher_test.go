package cert

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCertificateRefreshJobUsesDedicatedMeshIdentity(t *testing.T) {
	job := newDownloadUserCertJob("user-space-example", true)
	pod := job.Spec.Template
	if job.Namespace != "user-space-example" || pod.Spec.ServiceAccountName != "bfl-cert-refresh" ||
		pod.Labels["app.kubernetes.io/name"] != "bfl-cert-refresh" ||
		pod.Annotations["linkerd.io/inject"] != "enabled" ||
		pod.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
		t.Fatalf("unexpected certificate refresh Job identity: %+v", pod)
	}
	old := newDownloadUserCertJob("user-space-legacy", false).Spec.Template
	if old.Spec.ServiceAccountName != "" || len(old.Labels) != 0 || len(old.Annotations) != 0 {
		t.Fatal("a tenant without the dedicated ServiceAccount must retain its existing Job template")
	}
}

func TestCertificateRefreshJobUsesPreparedIdentity(t *testing.T) {
	const ns = "user-space-alice"
	for _, prepared := range []bool{false, true} {
		ctx := context.Background()
		client := fake.NewSimpleClientset()
		if prepared {
			_, err := client.CoreV1().ServiceAccounts(ns).Create(ctx, &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{Name: "bfl-cert-refresh", Namespace: ns},
			}, metav1.CreateOptions{})
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := createOrUpdateJob(ctx, client, ns); err != nil {
			t.Fatal(err)
		}
		job, err := client.BatchV1().Jobs(ns).Get(ctx, "download-user-cert", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		template := job.Spec.Template
		if (template.Spec.ServiceAccountName == "bfl-cert-refresh") != prepared ||
			(template.Annotations["linkerd.io/inject"] == "enabled") != prepared ||
			(template.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] == "true") != prepared {
			t.Fatalf("unexpected certificate refresh mesh enrollment: %s %v", template.Spec.ServiceAccountName, template.Annotations)
		}
	}
}
