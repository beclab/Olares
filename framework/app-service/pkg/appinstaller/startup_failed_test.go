package appinstaller

import (
	"errors"
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/errcode"
)

// The startup cause reaches the AM status message, and sentinel checks
// on the wrapped error still work.
func TestStartUpFailed(t *testing.T) {
	cause := errors.New(`app demo failed to start up: container "demo" is in CrashLoopBackOff`)
	err := StartUpFailed("demo", cause)
	if !strings.Contains(err.Error(), "CrashLoopBackOff") {
		t.Fatalf("err = %q, want the cause in it", err)
	}
	if !errors.Is(err, cause) {
		t.Fatal("errors.Is(err, cause) = false")
	}

	pending := StartUpFailed("demo", errcode.ErrPodPending)
	if !errors.Is(pending, errcode.ErrPodPending) {
		t.Fatal("ErrPodPending lost by wrapping")
	}

	if got := StartUpFailed("demo", nil).Error(); got != "app demo failed to start up" {
		t.Fatalf("nil cause = %q", got)
	}
}
