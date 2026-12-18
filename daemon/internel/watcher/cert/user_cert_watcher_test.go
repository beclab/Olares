package cert

import (
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"testing"
)

func TestCertificateRefreshDuringTenantUpgrade(t *testing.T) {
	const ns = "user-space-alice"
	ctx := t.Context()
	bfl := &apps.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "bfl", Namespace: ns, UID: "bfl", Annotations: map[string]string{"meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": ns}}}
	bfl.Spec.Template.Spec.ServiceAccountName = "bytetrade-controller"
	check := func(t *testing.T, k *fake.Clientset, wantSA string, blocked bool) {
		t.Helper()
		err := createOrUpdateJob(ctx, k, ns)
		job, getErr := k.BatchV1().Jobs(ns).Get(ctx, "download-user-cert", metav1.GetOptions{})
		if blocked {
			if err == nil || getErr == nil {
				t.Fatalf("unexpected fallback on missing identity: %v, %v", err, getErr)
			}
			return
		}
		if err != nil || getErr != nil {
			t.Fatalf("job failed: %v, %v", err, getErr)
		}
		pod := job.Spec.Template
		if pod.Spec.ServiceAccountName != wantSA || (pod.Annotations["linkerd.io/inject"] == "enabled") != (wantSA != "") {
			t.Fatal("wrong refresh identity")
		}
		if (wantSA != "" && pod.Annotations["config.linkerd.io/default-inbound-policy"] != "deny") || (wantSA == "" && len(pod.Annotations) != 0) {
			t.Fatal("only the injected refresh Job should deny inbound traffic")
		}
		if wantSA != "" && pod.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
			t.Fatal("expected a terminating native sidecar")
		}
	}
	check(t, fake.NewSimpleClientset(), "", true)
	check(t, fake.NewSimpleClientset(bfl.DeepCopy()), "", false)
	bfl.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
	check(t, fake.NewSimpleClientset(bfl.DeepCopy()), "", true)
	sa := &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "bfl-cert-refresh", Namespace: ns, UID: "refresh"}}
	check(t, fake.NewSimpleClientset(bfl.DeepCopy(), sa.DeepCopy()), sa.Name, false)
	now := metav1.Now()
	sa.DeletionTimestamp = &now
	check(t, fake.NewSimpleClientset(bfl.DeepCopy(), sa), "", true)
}
