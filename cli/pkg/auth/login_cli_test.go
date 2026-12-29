package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCLIChallenge(t *testing.T) {
	for _, mode := range []string{"interactive", "supplied", "cancel", "late", "script", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			var first, second atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/firstfactor":
					first.Add(1)
					var b map[string]any
					if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
						t.Error(err)
					}
					if mode == "legacy" {
						for _, k := range []string{"client_type", "client_id", "platform", "app_version"} {
							if _, ok := b[k]; ok {
								t.Errorf("unexpected %s", k)
							}
						}
						w.Write([]byte(`{"status":"OK","data":{"access_token":"single"}}`))
						return
					}
					if b["client_type"] != "cli" || b["client_id"] != "profile-id" || b["platform"] == nil {
						t.Error("missing CLI fields")
					}
					http.SetCookie(w, &http.Cookie{Name: "challenge", Value: "one", Path: "/"})
					w.Write([]byte(`{"status":"OK","data":{"access_token":"pending","session_id":"sid","fa2":true}}`))
				case "/api/secondfactor/totp":
					second.Add(1)
					var b map[string]string
					c, err := r.Cookie("challenge")
					if err != nil || c.Value != "one" || r.Header.Get("X-Authorization") != "pending" || json.NewDecoder(r.Body).Decode(&b) != nil || b["token"] != "123456" || b["password"] != "" {
						t.Error("wrong challenge")
					}
					if mode == "late" {
						w.WriteHeader(401)
						return
					}
					w.Write([]byte(`{"status":"OK","data":{"access_token":"complete"}}`))
				default:
					t.Error("extra request")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			req := LoginRequest{LocalName: "alice", OlaresID: "alice@example.test", AuthURL: server.URL, Password: "fixture", NeedTwoFactor: true, AcceptCookie: true, CLIClientID: "profile-id"}
			calls := 0
			req.PromptTOTP = func() (string, error) {
				calls++
				if mode == "cancel" {
					return "", context.Canceled
				}
				return "123456", nil
			}
			switch mode {
			case "supplied":
				req.TOTP = "123456"
			case "script":
				req.PromptTOTP = nil
			case "legacy":
				req.CLIClientID = ""
			}
			tok, err := Login(context.Background(), req)
			want := int32(1)
			switch mode {
			case "script", "cancel", "late":
				if mode != "late" {
					want = 0
				}
				if tok != nil || err == nil || (mode == "script" && !errors.Is(err, ErrTOTPRequired)) || (mode == "cancel" && !errors.Is(err, context.Canceled)) {
					t.Error("challenge did not fail closed")
				}
			case "legacy":
				want = 0
				if err != nil || tok.AccessToken != "single" {
					t.Error("legacy login failed")
				}
			default:
				if err != nil || tok.SessionID != "sid" || tok.AccessToken != "complete" {
					t.Error("did not retain session")
				}
			}
			if first.Load() != 1 || second.Load() != want || calls > 1 || ((mode == "supplied" || mode == "legacy") && calls != 0) {
				t.Errorf("first=%d second=%d prompts=%d", first.Load(), second.Load(), calls)
			}
		})
	}
}
