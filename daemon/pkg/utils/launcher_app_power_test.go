package utils

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAppService keeps one Windows, which takes a few reads to stop.
type fakeAppService struct {
	sync.Mutex
	state  string
	reads  int
	got    []string
	answer string
	status int
}

func (f *fakeAppService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	f.got = append(f.got, r.Header.Get("X-Bfl-User")+" "+r.Method+" "+r.URL.Path)
	if f.answer != "" {
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.answer))
		return
	}
	f.state = "resuming"
	if strings.HasSuffix(r.URL.Path, "/suspend") {
		f.state, f.reads = "stopping", 0
	}
	_, _ = w.Write([]byte(`{"code":200,"data":{"uid":"windows"}}`))
}

func (f *fakeAppService) list(_ context.Context, owner string) ([]LauncherApp, error) {
	f.Lock()
	defer f.Unlock()
	if f.reads++; f.state == "stopping" && f.reads > 2 {
		f.state = "stopped"
	}
	if owner != "alice" {
		return nil, nil
	}
	return []LauncherApp{{Name: "windows", State: f.state}}, nil
}

func (f *fakeAppService) requests() []string {
	f.Lock()
	defer f.Unlock()
	return slices.Clone(f.got)
}

func TestOperateLauncherApp(t *testing.T) {
	const base = "alice POST /app-service/v1/apps/windows/"
	setup := func(t *testing.T, f *fakeAppService) launcherAppPower {
		server := httptest.NewServer(f)
		t.Cleanup(server.Close)
		return launcherAppPower{list: f.list, http: server.Client(), base: server.URL, poll: time.Millisecond}
	}

	for action, want := range map[string][]string{
		StartLauncherApp:   {base + "resume"},
		StopLauncherApp:    {base + "suspend"},
		RestartLauncherApp: {base + "suspend", base + "resume"},
	} {
		t.Run(action, func(t *testing.T) {
			f := &fakeAppService{state: "running"}
			ctx, cancel := context.WithCancel(context.Background())
			err := setup(t, f).operate(ctx, "alice", "windows", action)
			cancel() // The request ends here; a restart goes on.
			if err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(5 * time.Second); len(f.requests()) < len(want) && time.Now().Before(deadline); {
				time.Sleep(time.Millisecond)
			}
			if got := f.requests(); !slices.Equal(got, want) {
				t.Errorf("app-service got %q", got)
			}
		})
	}

	t.Run("somebody else's", func(t *testing.T) {
		f := &fakeAppService{state: "running"}
		p := setup(t, f)
		for _, c := range [][2]string{{"bob", "windows"}, {"alice", "jellyfin"}} {
			if err := p.operate(context.Background(), c[0], c[1], StopLauncherApp); !errors.Is(err, ErrNoLauncherApp) {
				t.Errorf("%v: %v", c, err)
			}
		}
		if len(f.got) != 0 {
			t.Errorf("app-service got %q", f.got)
		}
	})

	for _, c := range []struct {
		status          int
		answer          string
		reason, message string
	}{
		{200, `{"code":422,"data":{"type":"computeBindingRequired","Data":{}}}`, "computeBindingRequired", "choose a GPU for this application in Market first"},
		{400, `{"code":400,"resource":"memory","message":"not enough memory","reason":"pressure"}`, "pressure", "not enough memory"},
	} {
		t.Run(c.reason, func(t *testing.T) {
			err := setup(t, &fakeAppService{state: "stopped", status: c.status, answer: c.answer}).operate(context.Background(), "alice", "windows", StartLauncherApp)
			var refused *AppRefusedError
			if !errors.As(err, &refused) || refused.Reason != c.reason || err.Error() != c.message {
				t.Errorf("%v", err)
			}
		})
	}
}
