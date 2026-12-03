package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func testEvent(sequence int64, device int) sessionEvent {
	address := fmt.Sprintf("00:00:00:00:%02X:%02X", device/256, device%256)
	return sessionEvent{Sequence: sequence, Operation: "connect", Adapter: "hci0", Address: address}
}

func TestEventQueuePushNeverBlocksWithoutReporter(t *testing.T) {
	queue := newEventQueue()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for sequence := int64(1); sequence <= 10_000; sequence++ {
			queue.Push(testEvent(sequence, int(sequence)%(maxPendingDevices+50)))
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Push blocked while nothing consumed the queue")
	}
	if got := queue.Len(); got != maxPendingDevices {
		t.Fatalf("pending devices = %d, want %d", got, maxPendingDevices)
	}
	if !queue.Push(testEvent(10_001, 1)) {
		t.Fatal("event for an already pending device was dropped")
	}
	event, _ := queue.Pop(context.Background())
	if event.Sequence <= 10_000-int64(maxPendingDevices+50) {
		t.Fatalf("queue kept a superseded event: %#v", event)
	}
}

func TestEventReporterDropsNonRetryableRejection(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bluez-gateway-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			var request deviceAccessRequest
			_ = readDeviceAccessFrame(connection, &request)
			_ = writeDeviceAccessFrame(connection, deviceAccessResponse{
				SchemaVersion: deviceAccessSchemaVersion, Type: deviceAccessErrorType,
				Code: "PERMISSION_DENIED", Message: "Pod has no active device access grant",
			})
			_ = connection.Close()
		}
	}()

	var mu sync.Mutex
	attempts := map[int64]int{}
	queue := newEventQueue()
	reporter := &eventReporter{
		queue: queue,
		report: func(ctx context.Context, event sessionEvent) error {
			mu.Lock()
			attempts[event.Sequence]++
			mu.Unlock()
			return reportBluetoothSessionEvent(ctx, socket, "token", deviceAccessRequest{Sequence: event.Sequence})
		},
		initialBackoff: time.Hour, maximumBackoff: time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reporter.Run(ctx)
	queue.Push(testEvent(1, 1))
	queue.Push(testEvent(2, 2))

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		delivered := attempts[1] == 1 && attempts[2] == 1
		mu.Unlock()
		if delivered && queue.Len() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reporter stalled on a non-retryable rejection: attempts=%v pending=%d", attempts, queue.Len())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEventReporterRetriesTransientFailureWithNewestEvent(t *testing.T) {
	queue := newEventQueue()
	reported := make(chan int64, 4)
	failed := make(chan struct{})
	reporter := &eventReporter{
		queue: queue,
		report: func(_ context.Context, event sessionEvent) error {
			if event.Sequence == 1 {
				close(failed)
				return errors.New("connect to device access agent: no such file or directory")
			}
			reported <- event.Sequence
			return nil
		},
		initialBackoff: 50 * time.Millisecond, maximumBackoff: 50 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go reporter.Run(ctx)
	queue.Push(testEvent(1, 1))
	<-failed
	queue.Push(testEvent(2, 1))

	select {
	case sequence := <-reported:
		if sequence != 2 {
			t.Fatalf("retried sequence %d, want the newer sequence 2", sequence)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("transient failure was not retried")
	}
	select {
	case sequence := <-reported:
		t.Fatalf("superseded event was reported again: %d", sequence)
	case <-time.After(150 * time.Millisecond):
	}
}
