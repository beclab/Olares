package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSpeechGenerationUsesHostProxyWithoutProfile(t *testing.T) {
	var submitted atomic.Int32
	serveSpeechGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /llm/media-cli/v1/generations":
			submitted.Add(1)
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || string(body["prompt"]) != `"read this"` ||
				string(body["speech"]) != `{"voice":"preset"}` || r.Header.Get("Idempotency-Key") != "turn-1" {
				t.Errorf("unexpected submission: %v %v", body, err)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"gen_test","media_type":"speech","status":"completed"}`))
		case "GET /llm/media-cli/v1/generations/gen_test":
			_, _ = w.Write([]byte(`{"id":"gen_test","media_type":"speech","status":"completed"}`))
		case "GET /llm/media-cli/v1/generations/gen_test/content":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("test speech"))
		default:
			t.Errorf("unexpected path: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})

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

func serveSpeechGeneration(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv(dataPlaneKeyEnv, "")
	t.Setenv(dataPlaneURLEnv, server.URL+"/llm/media-cli/v1")
}

func TestSpeechGenerationRetryReportsOriginalKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		lost func(*testing.T, http.ResponseWriter)
	}{
		{
			name: "supplied key and disconnected response",
			key:  "turn-1",
			lost: func(t *testing.T, w http.ResponseWriter) {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
			},
		},
		{
			name: "generated key and truncated response",
			lost: func(_ *testing.T, w http.ResponseWriter) {
				w.Header().Set("Content-Length", "64")
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"id":`)
			},
		},
		{
			name: "generated key and unreadable response body",
			lost: func(t *testing.T, w http.ResponseWriter) {
				conn, response, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				// Send a successful status followed by an invalid chunk length.
				_, _ = response.WriteString("HTTP/1.1 202 Accepted\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n")
				if err := response.Flush(); err != nil {
					t.Error(err)
				}
			},
		},
		{
			name: "generated key and malformed JSON",
			lost: func(_ *testing.T, w http.ResponseWriter) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"id":`)
			},
		},
		{
			name: "generated key and receipt with no ID",
			lost: func(_ *testing.T, w http.ResponseWriter) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"media_type":"speech","status":"queued"}`)
			},
		},
		{
			name: "generated key and empty receipt",
			lost: func(_ *testing.T, w http.ResponseWriter) {
				w.WriteHeader(http.StatusAccepted)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := make(chan string, 2)
			var attempts atomic.Int32
			serveSpeechGeneration(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/llm/media-cli/v1/generations" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				attempt := attempts.Add(1)
				if attempt > 2 {
					t.Errorf("unexpected extra submission")
					http.NotFound(w, r)
					return
				}
				keys <- r.Header.Get("Idempotency-Key")
				if attempt == 1 {
					tc.lost(t, w)
					return
				}
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"id":"gen_original","media_type":"speech","status":"queued"}`)
			})
			args := []string{"--model", "Olares/test", "--no-wait", "--output", "json"}
			submitArgs := args
			if tc.key != "" {
				submitArgs = append(submitArgs, "--idempotency-key", tc.key)
			}
			err := runVerb(t, newCallSpeechGenerationCommand(nil), append(submitArgs, "read this")...)
			var uncertain *WriteUncertainError
			if !errors.As(err, &uncertain) || attempts.Load() != 1 {
				t.Fatalf("expected one submission with an unknown result, got %v after %d submissions", err, attempts.Load())
			}
			key := <-keys
			if key == "" || (tc.key != "" && key != tc.key) || uncertain.IdempotencyKey != key ||
				!strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "--idempotency-key") ||
				strings.Contains(err.Error(), "no idempotency key") {
				t.Fatalf("sent key %q, got %v", key, err)
			}
			if err := runVerb(t, newCallSpeechGenerationCommand(nil), append(args, "--idempotency-key", key, "read this")...); err != nil {
				t.Fatal(err)
			}
			if attempts.Load() != 2 {
				t.Fatalf("expected one retry, got %d total submissions", attempts.Load())
			}
			if retryKey := <-keys; retryKey != key {
				t.Errorf("retry sent key %q, want %q", retryKey, key)
			}
		})
	}
}

func TestSpeechGenerationPreservesSubmissionRejection(t *testing.T) {
	serveSpeechGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/llm/media-cli/v1/generations" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"code":"invalid_request","message":"model does not support speech"}}`)
	})

	err := runVerb(t, newCallSpeechGenerationCommand(nil), "--model", "Olares/test", "--no-wait", "read this")
	var rejected *RouterError
	var uncertain *WriteUncertainError
	if !errors.As(err, &rejected) || rejected.Status != http.StatusBadRequest || errors.As(err, &uncertain) {
		t.Fatalf("expected the original Router rejection, got %v", err)
	}
}

func TestSpeechGenerationPollingDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		polls   int32
	}{
		{"between polls", 25 * time.Millisecond, 0},
		{"during a request", 3 * time.Second, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls atomic.Int32
			pollCanceled := make(chan struct{})
			serveSpeechGeneration(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST /llm/media-cli/v1/generations":
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"gen_wait","media_type":"speech","status":"queued"}`)
				case "GET /llm/media-cli/v1/generations/gen_wait":
					polls.Add(1)
					select {
					case <-r.Context().Done():
						close(pollCanceled)
					case <-time.After(4 * time.Second):
						_, _ = io.WriteString(w, `{"id":"gen_wait","media_type":"speech","status":"completed"}`)
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			err := runVerb(t, newCallSpeechGenerationCommand(nil),
				"--model", "Olares/test", "--timeout", tc.timeout.String(), "--output", "json", "read this")
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "--id gen_wait") ||
				polls.Load() != tc.polls {
				t.Fatalf("expected deadline and pickup instructions after %d polls, got %v after %d", tc.polls, err, polls.Load())
			}
			if tc.polls > 0 {
				select {
				case <-pollCanceled:
				case <-time.After(time.Second):
					t.Fatal("the in-flight poll was not canceled")
				}
			}
		})
	}
}

func TestSpeechGenerationRejectsOtherMediaIDs(t *testing.T) {
	serveSpeechGeneration(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/llm/media-cli/v1/generations/gen_image" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"id":"gen_image","media_type":"image","status":"completed"}`)
	})
	out := filepath.Join(t.TempDir(), "gen_image.png")
	err := runVerb(t, newCallSpeechGenerationCommand(nil), "--id", "gen_image", "--out", out)
	if err == nil || !strings.Contains(err.Error(), "requires a speech generation") {
		t.Fatalf("expected a media type error, got %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("expected the output path to be absent, got %v", err)
	}
}
