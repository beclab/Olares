package audiobroker

import (
	"bufio"
	"fmt"
	"os/exec"
	"strings"
)

// PulseEvent is one line printed by `pactl subscribe`, such as
// "Event 'change' on source #3".
type PulseEvent struct {
	Type     string
	Facility string
}

func ParsePulseEvent(line string) (PulseEvent, bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(line), "Event '")
	if !found {
		return PulseEvent{}, false
	}
	eventType, rest, found := strings.Cut(rest, "' on ")
	if !found {
		return PulseEvent{}, false
	}
	facility, _, _ := strings.Cut(rest, " ")
	if eventType == "" || facility == "" {
		return PulseEvent{}, false
	}
	return PulseEvent{Type: eventType, Facility: facility}, true
}

// FollowPulseEvents runs a configured `pactl subscribe` command and reports
// each event until the command exits. started runs once the subscription
// process is up, so callers can resynchronize state changed while they were
// not subscribed.
func FollowPulseEvents(command *exec.Cmd, started func(), onEvent func(PulseEvent)) error {
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	if command.Stderr == nil {
		command.Stderr = &stderr
	}
	if err := command.Start(); err != nil {
		return err
	}
	if started != nil {
		started()
	}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if event, ok := ParsePulseEvent(scanner.Text()); ok {
			onEvent(event)
		}
	}
	if scanner.Err() != nil {
		// Nothing reads stdout any more, so pactl would block on its next write.
		_ = command.Process.Kill()
	}
	waitErr := command.Wait()
	if waitErr == nil {
		waitErr = fmt.Errorf("subscription ended")
	}
	if message := strings.TrimSpace(stderr.String()); message != "" {
		return fmt.Errorf("pactl subscribe: %w: %s", waitErr, message)
	}
	return fmt.Errorf("pactl subscribe: %w", waitErr)
}
