package systemenv

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

//+kubebuilder:rbac:groups=sys.bytetrade.io,resources=systemenvs,verbs=get;list;watch

// ProcessEnvController synchronizes SystemEnv values into this process.
// Each service registers its own instance; CR migrations remain in app-service.
type ProcessEnvController struct {
	client.Client
	Scheme  *runtime.Scheme
	mu      sync.RWMutex
	applied map[client.ObjectKey]string
}

var legacyEnvAliases = map[string]string{
	"OLARES_SYSTEM_ROOT_PATH":    "OLARES_ROOT_DIR",
	"OLARES_SYSTEM_ROOTFS_TYPE":  "OLARES_FS_TYPE",
	"OLARES_SYSTEM_CUDA_VERSION": "CUDA_VERSION",
}

func (r *ProcessEnvController) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("systemenv-processenv").
		For(&sysv1alpha1.SystemEnv{}).
		Complete(r)
}

func (r *ProcessEnvController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	klog.Infof("Reconciling SystemEnv for process env: %s", req.NamespacedName)
	var systemEnv sysv1alpha1.SystemEnv
	if err := r.Get(ctx, req.NamespacedName, &systemEnv); err != nil {
		if client.IgnoreNotFound(err) == nil {
			r.mu.Lock()
			delete(r.applied, req.NamespacedName)
			r.mu.Unlock()
		}
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if err := SetEnvAndAlias(systemEnv.EnvName, systemEnv.GetEffectiveValue()); err != nil {
		return ctrl.Result{}, err
	}
	r.mu.Lock()
	if r.applied == nil {
		r.applied = make(map[client.ObjectKey]string)
	}
	r.applied[req.NamespacedName] = systemEnv.ResourceVersion
	r.mu.Unlock()
	return ctrl.Result{}, nil
}

// SetEnvAndAlias writes the effective value and its legacy alias; empty values are ignored.
func SetEnvAndAlias(envName, value string) error {
	// These pins come from deployment and bootstrap, never from mutable SystemEnv values.
	if strings.HasPrefix(envName, "TRAFFIC_") {
		return nil
	}
	if value == "" {
		klog.V(4).Infof("Skip setting env %s: empty effective value", envName)
		return nil
	}
	if err := os.Setenv(envName, value); err != nil {
		return fmt.Errorf("setenv %s failed: %w", envName, err)
	}
	klog.V(4).Infof("Set env %s", envName)
	if alias, ok := legacyEnvAliases[envName]; ok && alias != "" {
		if err := os.Setenv(alias, value); err != nil {
			return fmt.Errorf("setenv legacy alias %s for %s failed: %w", alias, envName, err)
		}
		klog.V(4).Infof("Set legacy env %s (alias of %s)", alias, envName)
	}
	return nil
}

// WaitForSync distinguishes successfully reconciled values from merely cached
// objects. Failed writes must retry before admission startup can continue.
func (r *ProcessEnvController) WaitForSync(ctx context.Context) error {
	return wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		var list sysv1alpha1.SystemEnvList
		if err := r.List(ctx, &list); err != nil {
			return false, err
		}
		r.mu.RLock()
		defer r.mu.RUnlock()
		for i := range list.Items {
			env := &list.Items[i]
			version, ok := r.applied[client.ObjectKeyFromObject(env)]
			if !ok || version != env.ResourceVersion {
				return false, nil
			}
		}
		return true, nil
	})
}

// LegacyAlias returns the compatibility name used by the app-service migration.
func LegacyAlias(name string) (string, bool) {
	alias, ok := legacyEnvAliases[name]
	return alias, ok
}
