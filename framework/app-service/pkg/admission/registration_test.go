package admission

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestInitialRegistrationFailurePreventsStartup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var calls atomic.Int32
	err := RegisterOnStart(ctx, func(context.Context) error { calls.Add(1); return errors.New("API unavailable") })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("registration failure did not block startup: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("unexpected registration attempts before timeout: %d", calls.Load())
	}
}
func TestInitialRegistrationRetriesAfterTransientFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var calls atomic.Int32
	err := RegisterOnStart(ctx, func(context.Context) error {
		if calls.Add(1) == 1 {
			return errors.New("temporary update failure")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected startup retry, got %d attempts", calls.Load())
	}
}
