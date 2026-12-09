package systemcomponents

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
)

type pollingSource struct {
	fakeSource
	checks    int
	ready     bool
	readError error
}

func (s *pollingSource) StatefulSets(context.Context) ([]*appsv1.StatefulSet, error) {
	s.checks++
	if s.readError != nil {
		return nil, s.readError
	}
	var readyReplicas int32
	if s.ready && s.checks > 1 {
		readyReplicas = 1
	}
	return []*appsv1.StatefulSet{natsStatefulSet(readyReplicas)}, nil
}

func TestWaitRetriesUntilWorkloadIsReady(t *testing.T) {
	source := &pollingSource{ready: true}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := Wait(ctx, time.Millisecond, func(ctx context.Context) error {
		return NewChecker(source).Check(ctx, natsComponent)
	}); err != nil {
		t.Fatal(err)
	}
	if source.checks != 2 {
		t.Fatalf("got %d readiness checks, want 2", source.checks)
	}
}

func TestWaitPreservesReadinessOnTimeout(t *testing.T) {
	source := &pollingSource{}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	err := Wait(ctx, time.Millisecond, func(ctx context.Context) error {
		return NewChecker(source).Check(ctx, natsComponent)
	})
	var notReady *NotReadyError
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &notReady) || !strings.Contains(err.Error(), "os-platform/nats") {
		t.Fatalf("want timeout with the last readiness error, got %v", err)
	}
}

func TestWaitReturnsClusterReadErrorImmediately(t *testing.T) {
	readError := errors.New("connection refused")
	source := &pollingSource{readError: readError}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := Wait(ctx, time.Millisecond, func(ctx context.Context) error {
		return NewChecker(source).Check(ctx, natsComponent)
	})
	if !errors.Is(err, readError) || source.checks != 1 {
		t.Fatalf("want one check and the original read error, got %d checks and %v", source.checks, err)
	}
}
