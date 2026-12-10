package observation

import (
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestJWKSReceiptRequiresCurrentVerifiedIngress(t *testing.T) {
	ctx := t.Context()
	const token = "deployment/2//12345678-1234-1234-1234-123456789012"
	record := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: catalog.Owner, Namespace: "kube-system"}, Data: map[string]string{"jwks-request": token}}
	kube := fake.NewSimpleClientset(record.DeepCopy())
	np := catalog.JWKSIngress()
	api := kube.NetworkingV1().NetworkPolicies(np.Namespace)
	check := func(want string) {
		t.Helper()
		cms := kube.CoreV1().ConfigMaps(record.Namespace)
		live, err := cms.Get(ctx, record.Name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := observe(ctx, kube, nil, live, nil); err != nil {
			t.Fatal(err)
		}
		live, err = cms.Get(ctx, record.Name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := live.Data["jwks-ready"]; got != want {
			t.Fatalf("readiness receipt = %q, want %q", got, want)
		}
	}
	check("")
	np.Labels[catalog.OwnerLabel] = "another-writer"
	np, err := api.Create(ctx, np, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	check("")
	np.Labels[catalog.OwnerLabel] = catalog.Owner
	if _, err := api.Update(ctx, np, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(token)
	// Each fresh request must observe current policy, even after a prior success.
	if err := api.Delete(ctx, np.Name, meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	cms := kube.CoreV1().ConfigMaps(record.Namespace)
	if _, err := cms.Patch(ctx, record.Name, types.MergePatchType, []byte(`{"data":{"jwks-request":"deployment/3//12345678-1234-1234-1234-123456789012"}}`), meta.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
	check(token)
}
