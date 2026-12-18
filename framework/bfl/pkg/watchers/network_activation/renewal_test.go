package network_activation

import (
	"slices"
	"testing"

	"bytetrade.io/web3os/bfl/pkg/constants"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRenewalIdentity(t *testing.T) {
	c := renewCertCronJob("user-space-alice", "1 2 3 4 ?")
	p := c.Spec.JobTemplate.Spec.Template
	if p.Spec.ServiceAccountName == nil || *p.Spec.ServiceAccountName != "bfl-cert-refresh" || p.Annotations["linkerd.io/inject"] != "enabled" || p.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] != "true" {
		t.Fatal("missing dedicated meshed identity")
	}
	if got := p.Annotations["config.linkerd.io/default-inbound-policy"]; got != "deny" {
		t.Fatalf("renewal Pod default inbound policy = %q, want deny", got)
	}
	if len(p.Spec.Containers) != 1 || !slices.Equal(p.Spec.Containers[0].Command, []string{"wget", "--header", "X-FROM-CRONJOB: true", "-qS", "-O", "/dev/null", "http://bfl.user-space-alice/bfl/backend/v1/re-download-cert"}) {
		t.Fatal("unexpected renewal call")
	}
}

func TestRenewalApplyRequiresLiveIdentity(t *testing.T) {
	const ns = "user-space-alice"
	const expiry = "2027-04-10T02:01:00Z"
	old := constants.Namespace
	constants.Namespace = ns
	t.Cleanup(func() { constants.Namespace = old })

	ctx := t.Context()
	account := &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "bfl-cert-refresh", Namespace: ns, UID: "live"}}
	missingUID, deleting, other := account.DeepCopy(), account.DeepCopy(), account.DeepCopy()
	missingUID.UID = ""
	now := metav1.Now()
	deleting.DeletionTimestamp = &now
	other.Namespace = "user-space-bob"
	for _, tc := range []struct {
		name    string
		account *core.ServiceAccount
		expires string
	}{
		{"other tenant only", other, expiry},
		{"missing UID", missingUID, expiry},
		{"terminating", deleting, expiry},
		{"invalid expiry", account, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := fake.NewClientset(tc.account)
			s := Subscriber{client: entryClient{k: k}}
			if err := s.applyRenewCertCronJob(ctx, tc.expires); err == nil {
				t.Fatal("unexpected renewal scheduling success")
			}
			for _, action := range k.Actions() {
				if !action.Matches("get", "serviceaccounts") || action.GetNamespace() != ns {
					t.Fatalf("unexpected %s on %s in %s", action.GetVerb(), action.GetResource().Resource, action.GetNamespace())
				}
			}
		})
	}

	k := fake.NewClientset(account)
	s := Subscriber{client: entryClient{k: k}}
	for range 2 {
		if err := s.applyRenewCertCronJob(ctx, expiry); err != nil {
			t.Fatal(err)
		}
		job, err := k.BatchV1().CronJobs(ns).Get(ctx, "expired-download-cert", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		pod := job.Spec.JobTemplate.Spec.Template
		if job.Spec.Schedule != "1 2 3 4 ?" || job.Spec.ConcurrencyPolicy != batch.ForbidConcurrent ||
			pod.Spec.ServiceAccountName != account.Name || pod.Annotations["config.linkerd.io/default-inbound-policy"] != "deny" {
			t.Fatal("renewal schedule or Pod security changed on apply")
		}
	}
}
