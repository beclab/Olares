package access

import (
	"context"
	"fmt"
	"os"
	"time"

	core "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const ManagedKey = Group + "/managed"

// Resolve the installation once, before starting controllers. Subsequent
// reconciles compare this UID with the live namespace and admission pins.
func ResolveInstallation(ctx context.Context, reader client.Reader, key string) error {
	if os.Getenv(key) != "auto" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var control core.Namespace
	if err := reader.Get(ctx, client.ObjectKey{Name: Namespace}, &control); err != nil {
		return err
	}
	if control.UID == "" || control.DeletionTimestamp != nil || control.Labels[ManagedKey] != "true" {
		return fmt.Errorf("unmanaged access namespace")
	}
	return os.Setenv(key, string(control.UID))
}
