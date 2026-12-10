package admission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/systemenv"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"
)

type environmentCountingClient struct {
	client.Client
	gets atomic.Int32
}

func (c *environmentCountingClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, ok := obj.(*sysv1alpha1.SystemEnv); ok {
		c.gets.Add(1)
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

func TestEnvironmentControllerRetriesAndTracksChanges(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}
	t.Setenv("ADMISSION_ENV_RETRY_TEST", "")
	data, err := os.ReadFile(filepath.Join("..", "..", ".olares", "config", "cluster", "crds", "sys.bytetrade.io_systemenvs.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	crd := &apiextensionsv1.CustomResourceDefinition{}
	if err := yaml.Unmarshal(data, crd); err != nil {
		t.Fatal(err)
	}
	environment := &envtest.Environment{CRDs: []*apiextensionsv1.CustomResourceDefinition{crd}}
	config, err := environment.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := environment.Stop(); err != nil {
			t.Error(err)
		}
	})
	scheme := runtime.NewScheme()
	if err := sysv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	direct, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	object := &sysv1alpha1.SystemEnv{ObjectMeta: metav1.ObjectMeta{Name: "retry-test"}, EnvVarSpec: sysv1alpha1.EnvVarSpec{EnvName: "INVALID=ENV", Value: "configured"}}
	if err := direct.Create(context.Background(), object); err != nil {
		t.Fatal(err)
	}
	mgr, err := ctrl.NewManager(config, ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
	if err != nil {
		t.Fatal(err)
	}
	counted := &environmentCountingClient{Client: mgr.GetClient()}
	r := &systemenv.ProcessEnvController{Client: counted, Scheme: scheme}
	if err := ctrl.NewControllerManagedBy(mgr).Named("admission-env-retry-test").For(&sysv1alpha1.SystemEnv{}).Complete(r); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	stopped := false
	t.Cleanup(func() {
		cancel()
		if !stopped {
			<-done
		}
	})
	if err := wait.PollUntilContextTimeout(ctx, 10*time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) { return counted.gets.Load() >= 2, nil }); err != nil {
		t.Fatal("controller did not retry returned setenv errors:", err)
	}
	blocked, stopBlocked := context.WithTimeout(ctx, 20*time.Millisecond)
	err = r.WaitForSync(blocked)
	stopBlocked()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("invalid environment incorrectly signaled initial sync: %v", err)
	}
	object.EnvName = "ADMISSION_ENV_RETRY_TEST"
	if err := direct.Update(ctx, object); err != nil {
		t.Fatal(err)
	}
	ready, stopReady := context.WithTimeout(ctx, 5*time.Second)
	defer stopReady()
	if err := r.WaitForSync(ready); err != nil {
		t.Fatal(err)
	}
	if os.Getenv(object.EnvName) != "configured" {
		t.Fatal("retry/update did not apply value")
	}
	cancel()
	stopErr := <-done
	stopped = true
	if stopErr != nil {
		t.Fatal(stopErr)
	}
	// Exercise the production manager wrapper's startup signal, live updates and shutdown.
	processCtx, stopProcess := context.WithCancel(context.Background())
	processReady := make(chan struct{})
	processErr := make(chan error, 1)
	go func() { processErr <- SyncEnvironment(processCtx, config, processReady) }()
	processStopped := false
	t.Cleanup(func() {
		stopProcess()
		if !processStopped {
			<-processErr
		}
	})
	select {
	case <-processReady:
	case err := <-processErr:
		processStopped = true
		t.Fatalf("environment manager stopped early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("initial sync never completed")
	}
	if err := direct.Get(context.Background(), client.ObjectKeyFromObject(object), object); err != nil {
		t.Fatal(err)
	}
	object.Value = "updated"
	if err := direct.Update(context.Background(), object); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(processCtx, 10*time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) { return os.Getenv(object.EnvName) == "updated", nil }); err != nil {
		t.Fatal("watch update was not applied:", err)
	}
	stopProcess()
	processStopErr := <-processErr
	processStopped = true
	if processStopErr != nil {
		t.Fatal(processStopErr)
	}
}
