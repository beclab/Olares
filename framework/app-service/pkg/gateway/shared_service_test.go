package gateway

import (
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSharedEntranceResolutionPrefersLocalAndRequiresOneSharedReceiver(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := core.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := t.Context()
	a := &app.Application{Spec: app.ApplicationSpec{Name: "demo", Namespace: "demo-alice"}}
	check := func(want string) {
		t.Helper()
		svc, err := ResolveSharedEntranceService(ctx, c, a, "web")
		if want == "" {
			if err == nil {
				t.Fatal("unexpected shared receiver", svc.Namespace)
			}
			return
		}
		if err != nil || svc.Namespace != want {
			t.Fatal(svc, err)
		}
	}
	service := func(ns string) *core.Service {
		return &core.Service{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: "web"}}
	}
	check("")
	for _, tc := range []struct{ ns, application, resolved string }{
		{"user-space-bob", "demo", ""},
		{"foreign-shared", "other", ""},
		{"unowned-shared", "", ""},
		{"demo-shared", "demo", "demo-shared"},
		{"another-shared", "other", "demo-shared"},
		{"extra-shared", "demo", ""},
	} {
		if err := c.Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: tc.ns, Labels: map[string]string{NamespaceSharedLabel: "true", constants.ApplicationNameLabel: tc.application}}}); err != nil {
			t.Fatal(err)
		}
		if err := c.Create(ctx, service(tc.ns)); err != nil {
			t.Fatal(err)
		}
		check(tc.resolved)
	}
	if err := c.Create(ctx, service(a.Spec.Namespace)); err != nil {
		t.Fatal(err)
	}
	check(a.Spec.Namespace)
}
