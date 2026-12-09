package main

import (
	"context"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// The optional source APIs appear after K3s bootstrap. A full inventory also
// detects lost watches and grants deleted while the controller was down.
func transportWorker(name string, readerWriter client.Client, sync func(context.Context, client.Client) error) manager.RunnableFunc {
	return func(ctx context.Context) error {
		logger := log.FromContext(ctx).WithName(name)
		for ctx.Err() == nil {
			if err := sync(ctx, readerWriter); err != nil && ctx.Err() == nil {
				logger.Error(err, "Reconcile transport policies")
			}
			timer := time.NewTimer(10 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
		}
		return nil
	}
}
