package systemenv

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestProcessEnvironmentReconcile(t *testing.T) {
	for _, tc := range []struct{ name, value, defaultValue, want string }{
		{"value wins", "configured", "fallback", "configured"},
		{"default value", "", "fallback", "fallback"},
		{"empty keeps existing", "", "", "previous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const key = "ADMISSION_ENV_RECONCILE_TEST"
			t.Setenv(key, "previous")
			scheme := runtime.NewScheme()
			if err := sysv1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			object := &sysv1alpha1.SystemEnv{ObjectMeta: metav1.ObjectMeta{Name: "test"}, EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: key, Value: tc.value, Default: tc.defaultValue}}
			r := &ProcessEnvController{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(object).Build()}
			if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Name: "test"}}); err != nil {
				t.Fatal(err)
			}
			if value := os.Getenv(key); value != tc.want {
				t.Fatalf("env=%q, want %q", value, tc.want)
			}
			if err := r.WaitForSync(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, alias := range legacyEnvAliases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "")
			t.Setenv(alias, "")
			if err := SetEnvAndAlias(name, "test-value"); err != nil {
				t.Fatal(err)
			}
			if os.Getenv(name) != "test-value" || os.Getenv(alias) != "test-value" {
				t.Fatal("legacy alias differs from app-service behavior")
			}
		})
	}
}

func TestEnvironmentReconcileReturnsWriteErrorAndDoesNotSignalSync(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sysv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	object := &sysv1alpha1.SystemEnv{ObjectMeta: metav1.ObjectMeta{Name: "invalid"}, EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "INVALID=ENV", Value: "value"}}
	r := &ProcessEnvController{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(object).Build()}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Name: "invalid"}}); err == nil {
		t.Fatal("setenv error was swallowed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := r.WaitForSync(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("failed write incorrectly marked synced: %v", err)
	}
	if err := r.Delete(context.Background(), object); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Name: "invalid"}}); err != nil {
		t.Fatal("deleted resource should be ignored:", err)
	}
}
