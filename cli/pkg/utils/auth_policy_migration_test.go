package utils

import (
	"context"
	"encoding/json"
	"testing"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	"github.com/stretchr/testify/require"
)

func TestAuthMigrationResumesOnlyTheVerifiedEnrollment(t *testing.T) {
	ctx := context.Background()
	scope := frameworkmesh.LegacyAuth{Enforce: true, ActivationTenants: []string{"alice"}}
	wanted, err := scope.Objects()
	require.NoError(t, err)
	kube := kubefake.NewSimpleClientset()
	dc := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	if err := handoffAuthPolicies(ctx, kube, dc, scope, wanted); err == nil {
		t.Fatal("imported a missing legacy object")
	}
	if list, err := kube.CoreV1().ConfigMaps(frameworkRelease).List(ctx, meta.ListOptions{}); err != nil || len(list.Items) != 0 {
		t.Fatal("partial preflight persisted authorization", err)
	}
	record, _ := json.Marshal(scope)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Namespace: frameworkRelease, Name: frameworkmesh.AuthEnrollmentName, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Data: map[string]string{"enrollment": string(record)}, Immutable: ptr.To(true)}
	if _, err := kube.CoreV1().ConfigMaps(frameworkRelease).Create(ctx, cm, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for i := range wanted {
		obj := wanted[i].DeepCopy()
		obj.SetLabels(map[string]string{catalog.OwnerLabel: catalog.Owner, frameworkmesh.MigratedLabel: "auth-backend"})
		obj.SetAnnotations(map[string]string{"helm.sh/resource-policy": "keep"})
		gvr, _ := frameworkmesh.Resource(obj.GetKind())
		if _, err := dc.Resource(gvr).Namespace(frameworkRelease).Create(ctx, obj, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		require.NoError(t, handoffAuthPolicies(ctx, kube, dc, scope, wanted))
	}
	scope.ActivationTenants = []string{"bob"}
	if err := handoffAuthPolicies(ctx, kube, dc, scope, wanted); err == nil {
		t.Fatal("accepted another tenant on retry")
	}
}
