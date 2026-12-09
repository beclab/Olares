package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestSpeechGenerationUsesHostProxyWithoutProfile(t *testing.T) {
	var submitted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /llm/media-cli/v1/generations":
			submitted.Add(1)
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || string(body["prompt"]) != `"read this"` ||
				string(body["speech"]) != `{"voice":"preset"}` || r.Header.Get("Idempotency-Key") != "turn-1" {
				t.Errorf("unexpected submission: %v %v", body, err)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"gen_test","status":"completed"}`))
		case "GET /llm/media-cli/v1/generations/gen_test":
			_, _ = w.Write([]byte(`{"id":"gen_test","status":"completed"}`))
		case "GET /llm/media-cli/v1/generations/gen_test/content":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("test speech"))
		default:
			t.Errorf("unexpected path: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv(dataPlaneKeyEnv, "")
	t.Setenv(dataPlaneURLEnv, server.URL+"/llm/media-cli/v1")

	submit := newCallSpeechGenerationCommand(nil)
	submit.SetArgs([]string{"--model", "Olares/test", "--voice", "preset", "--format", "mp3", "--no-wait", "--idempotency-key", "turn-1", "--output", "json", "--", "read this"})
	if err := submit.Execute(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "speech.mp3")
	collect := newCallSpeechGenerationCommand(nil)
	collect.SetArgs([]string{"--id", "gen_test", "--out", out})
	if err := collect.Execute(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "test speech" || submitted.Load() != 1 {
		t.Fatalf("speech=%q err=%v submissions=%d", got, err, submitted.Load())
	}
}
