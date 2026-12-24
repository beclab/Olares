package download

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResumeOnlySameRelease(t *testing.T) {
	for _, tc := range []struct {
		name, url, etag, wantRange string
		status                     int
		contentRange, body, want   string
	}{
		{"resume", "/one", `"a"`, "bytes=3-", 206, "bytes 3-5/6", "def", "abcdef"},
		{"hotfix", "/two", `"a"`, "", 200, "", "123456", "123456"},
		{"weakETag", "/one", `W/"a"`, "", 200, "", "123456", "123456"},
		{"rangeIgnored", "/one", `"a"`, "bytes=3-", 200, "", "123456", "123456"},
		{"badOffset", "/one", `"a"`, "bytes=3-", 206, "bytes 2-4/6", "cde", ""},
		{"changedETag", "/one", `"a"`, "bytes=3-", 206, "bytes 3-5/6", "def", ""},
		{"badRange", "/one", `"a"`, "bytes=3-", 416, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "package")
			if err := os.WriteFile(dst, []byte("previous"), 0644); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := os.Stat(dst + ".part"); os.IsNotExist(err) {
					w.Header().Set("ETag", tc.etag)
					w.Header().Set("Content-Length", "6")
					fmt.Fprint(w, "abc")
					return
				}
				if got := r.Header.Get("Range"); got != tc.wantRange {
					t.Errorf("Range=%q, want %q", got, tc.wantRange)
				}
				if tc.wantRange != "" && r.Header.Get("If-Range") != tc.etag {
					t.Error("missing validator")
				}
				if tc.name == "changedETag" {
					w.Header().Set("ETag", `"b"`)
				} else {
					w.Header().Set("ETag", tc.etag)
				}
				w.Header().Set("Content-Range", tc.contentRange)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			if err := Fetch(t.Context(), server.URL+"/one", dst, nil); err == nil {
				t.Fatal("truncated download succeeded")
			}
			if got, _ := os.ReadFile(dst); string(got) != "previous" {
				t.Fatal("partial published")
			}
			if got, _ := os.ReadFile(dst + ".part"); string(got) != "abc" {
				t.Fatalf("missing partial: %q", got)
			}
			err := Fetch(t.Context(), server.URL+tc.url, dst, nil)
			if tc.want == "" {
				if err == nil {
					t.Fatal("invalid response accepted")
				}
				if got, _ := os.ReadFile(dst); string(got) != "previous" {
					t.Fatal("invalid data published")
				}
				if _, e := os.Stat(dst + ".part.meta"); !os.IsNotExist(e) {
					t.Fatal("invalid response not reset")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(dst)
			if err != nil || string(got) != tc.want {
				t.Fatalf("got %q %v", got, err)
			}
			for _, suffix := range []string{".part", ".part.meta"} {
				if _, err := os.Stat(dst + suffix); !os.IsNotExist(err) {
					t.Errorf("left %s", suffix)
				}
			}
		})
	}
}

func TestIdleTimeoutOnlyWithoutProgress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 8; i++ {
			fmt.Fprint(w, "1")
			w.(http.Flusher).Flush()
			if r.URL.Path == "/stall" {
				<-r.Context().Done()
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	}))
	defer server.Close()
	dst := filepath.Join(t.TempDir(), "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := fetch(ctx, server.URL+"/slow", dst, nil, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := fetch(ctx, server.URL+"/stall", dst, nil, 200*time.Millisecond); err == nil || !strings.Contains(err.Error(), "no download progress") {
		t.Fatalf("stall = %v", err)
	}
	cancel()
	if err := Fetch(ctx, server.URL+"/slow", dst, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
