package admission

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/klog/v2"
)

// RegisterOnStart gates readiness on successful initial registration.
// Failed attempts are retried during startup; no background registration runs.
func RegisterOnStart(ctx context.Context, register func(context.Context) error) error {
	initialCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var lastErr error
	err := wait.PollUntilContextCancel(initialCtx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		lastErr = register(ctx)
		if lastErr != nil {
			klog.ErrorS(lastErr, "Admission registration failed; retrying")
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("initial admission registration: %w (last error: %v)", err, lastErr)
	}
	klog.Info("Admission webhooks registered against os-framework/app-admission")
	return nil
}
