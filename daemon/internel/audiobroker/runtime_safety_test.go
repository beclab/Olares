package audiobroker

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestRunBrokerTaskRecoversPanic(t *testing.T) {
	err := runBrokerTask("test component", func() error {
		panic("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "test component panic: boom") {
		t.Fatalf("panic error=%v", err)
	}
}

func TestCommandOutputLimit(t *testing.T) {
	command := exec.Command("sh", "-c", "printf 12345")
	_, err := commandOutput(command, 4)
	if err == nil || !strings.Contains(err.Error(), "exceeds 4 bytes") {
		t.Fatalf("oversized output error=%v", err)
	}

	command = exec.Command("sh", "-c", "printf 1234")
	output, err := commandOutput(command, 4)
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != "1234" {
		t.Fatalf("output=%q", output)
	}
}

func TestRunBrokerTaskReturnsError(t *testing.T) {
	want := errors.New("failed")
	if got := runBrokerTask("test component", func() error { return want }); !errors.Is(got, want) {
		t.Fatalf("error=%v want=%v", got, want)
	}
}
