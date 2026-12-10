package callerjwt

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func writeJWKSCA(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ca.crt"), []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatalf("write ca: %v", err)
	}
	certPath := filepath.Join(dir, "server.crt")
	if err := os.WriteFile(certPath, []byte("unused"), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	t.Setenv("WEBHOOK_TLS_CERT", certPath)
	t.Setenv("WEBHOOK_TLS_KEY", filepath.Join(dir, "server.key"))
}

func jwksTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("scheme: %v", err)
	}
	if err := networkingv1.AddToScheme(scheme); err != nil {
		t.Fatalf("net scheme: %v", err)
	}
	return scheme
}

// A ConfigMap update that loses a race (the object changed since it
// was read) is retried instead of failing. At startup that failure used
// to stop the manager.
func TestReconcileJWKSCAConfigMap_RetriesConflict(t *testing.T) {
	writeJWKSCA(t)
	scheme := jwksTestScheme(t)
	existing := &corev1.ConfigMap{}
	existing.Name = JWKSCAConfigMapName
	existing.Namespace = JWKSServiceNamespace
	existing.Data = map[string]string{JWKSCAConfigMapDataKey: "old"}

	var conflicts atomic.Int32
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).
		WithInterceptorFuncs(interceptor.Funcs{
			Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, ok := obj.(*corev1.ConfigMap); ok && conflicts.Add(1) == 1 {
					return apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, obj.GetName(),
						errString("the object has been modified"))
				}
				return cl.Update(ctx, obj, opts...)
			},
		}).Build()

	r := &IssuerReconciler{Client: c, Scheme: scheme}
	if err := r.reconcileJWKSCAConfigMap(context.Background()); err != nil {
		t.Fatalf("reconcileJWKSCAConfigMap: %v", err)
	}
	if conflicts.Load() < 2 {
		t.Fatalf("update attempts = %d, want a retry after the conflict", conflicts.Load())
	}
	cm := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: JWKSServiceNamespace, Name: JWKSCAConfigMapName}, cm); err != nil {
		t.Fatalf("get cm: %v", err)
	}
	if cm.Data[JWKSCAConfigMapDataKey] == "old" {
		t.Fatal("ca.crt not updated after the retry")
	}
}

// A create that loses to another writer (AlreadyExists) falls through
// to an update on the retry.
func TestReconcileJWKSCAConfigMap_RetriesAlreadyExists(t *testing.T) {
	writeJWKSCA(t)
	scheme := jwksTestScheme(t)
	var creates atomic.Int32
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithInterceptorFuncs(interceptor.Funcs{
			Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if _, ok := obj.(*corev1.ConfigMap); ok && creates.Add(1) == 1 {
					// Another writer got there first.
					other := obj.DeepCopyObject().(client.Object)
					if err := cl.Create(ctx, other, opts...); err != nil {
						return err
					}
					return apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, obj.GetName())
				}
				return cl.Create(ctx, obj, opts...)
			},
		}).Build()

	r := &IssuerReconciler{Client: c, Scheme: scheme}
	if err := r.reconcileJWKSCAConfigMap(context.Background()); err != nil {
		t.Fatalf("reconcileJWKSCAConfigMap: %v", err)
	}
}

// ensureIssuer called at once from several goroutines (the JWKS server
// and the controller at manager start) builds one issuer and fails none
// of them.
func TestEnsureIssuer_Concurrent(t *testing.T) {
	writeJWKSCA(t)
	scheme := jwksTestScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	r := &IssuerReconciler{Client: c, Scheme: scheme, checkIngress: func(context.Context) error { return nil }}

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	issuers := make(chan *Issuer, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.ensureIssuer(context.Background()); err != nil {
				errs <- err
				return
			}
			issuers <- r.Issuer()
		}()
	}
	wg.Wait()
	close(errs)
	close(issuers)
	for err := range errs {
		t.Fatalf("ensureIssuer: %v", err)
	}
	var first *Issuer
	for is := range issuers {
		if is == nil {
			t.Fatal("Issuer() = nil after ensureIssuer")
		}
		if first == nil {
			first = is
		} else if is != first {
			t.Fatal("ensureIssuer built more than one issuer")
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
