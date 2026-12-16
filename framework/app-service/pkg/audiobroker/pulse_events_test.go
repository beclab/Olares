package audiobroker

import (
	"os/exec"
	"strings"
	"testing"
)

func TestParsePulseEvent(t *testing.T) {
	cases := map[string]PulseEvent{
		"Event 'change' on source #3":      {Type: "change", Facility: "source"},
		"Event 'new' on source-output #12": {Type: "new", Facility: "source-output"},
		"Event 'remove' on card #1\n":      {Type: "remove", Facility: "card"},
		"Event 'change' on server -1":      {Type: "change", Facility: "server"},
		"Daemon not responding":            {},
		"Event 'change' source #3":         {},
		"Event '' on sink #4":              {},
	}
	for line, want := range cases {
		got, ok := ParsePulseEvent(line)
		if ok != (want != PulseEvent{}) || got != want {
			t.Errorf("ParsePulseEvent(%q) = %+v, %v; want %+v", line, got, ok, want)
		}
	}
}

func TestFollowPulseEventsReportsEventsAndExit(t *testing.T) {
	command := exec.Command("sh", "-c", `printf "Event 'change' on sink #1\nnoise\nEvent 'new' on card #2\n"; echo gone >&2; exit 1`)
	started := false
	var facilities []string
	err := FollowPulseEvents(command, func() { started = true }, func(event PulseEvent) {
		facilities = append(facilities, event.Facility)
	})
	if !started {
		t.Fatal("started was not called")
	}
	if strings.Join(facilities, ",") != "sink,card" {
		t.Fatalf("events = %v", facilities)
	}
	if err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("exit error = %v, want stderr included", err)
	}
}
