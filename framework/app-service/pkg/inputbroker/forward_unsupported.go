//go:build !linux

package inputbroker

import (
	"context"
	"fmt"
)

func forwardEvents(context.Context, *Slot, string) error {
	return fmt.Errorf("input forwarding requires Linux")
}
func resetSlot(*Slot) {}
