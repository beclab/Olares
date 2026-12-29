package profile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/beclab/Olares/cli/internal/keychain/keychainfake"
	"github.com/beclab/Olares/cli/pkg/auth"
	"github.com/beclab/Olares/cli/pkg/cliconfig"
	"github.com/beclab/Olares/cli/pkg/whoami"
)

func TestCLIReportVersion(t *testing.T) {
	for _, tc := range []struct {
		version                   string
		fallback, managed, report bool
	}{
		{"1.12.8", false, false, false}, {"1.12.8-20260101", true, false, false},
		{"", true, false, false}, {"1.12.9-20261217", false, false, true},
		{"1.12.9-20261217", true, false, true}, {"1.12.9", true, true, false},
	} {
		t.Run(fmt.Sprintf("%s/settings=%t/managed=%t", tc.version, tc.fallback, tc.managed), func(t *testing.T) {
			var reads, reports atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" && r.URL.Path == whoami.OlaresInfoEndpoint {
					reads.Add(1)
					fmt.Fprintf(w, `{"code":0,"data":{"osVersion":%q}}`, tc.version)
					return
				}
				if r.Method != "POST" || r.URL.Path != "/api/device" {
					t.Error("unexpected request")
					return
				}
				reports.Add(1)
				var data map[string]string
				name, _ := os.Hostname()
				if json.NewDecoder(r.Body).Decode(&data) != nil || data["device_name"] != name || data["client_id"] != "profile-id" || data["client_type"] != "cli" {
					t.Error("wrong CLI report")
				}
			}))
			defer server.Close()
			profile := cliconfig.ProfileConfig{OlaresID: "alice@example.test", ClientID: "profile-id", Managed: tc.managed}
			var result *whoami.VersionResult
			if !tc.fallback {
				result = &whoami.VersionResult{Version: semver.MustParse(tc.version)}
			}
			client := whoami.NewHTTPClientWithToken(server.URL, profile.OlaresID, "test", false)
			reportCLIName(context.Background(), client, result, profile)
			if (reports.Load() == 1) != tc.report || reports.Load() > 1 || (reads.Load() == 1) != (tc.fallback && !tc.managed) {
				t.Errorf("reads=%d reports=%d", reads.Load(), reports.Load())
			}
		})
	}
}

func TestCLIProfileIdentity(t *testing.T) {
	t.Setenv("OLARES_CLI_HOME", t.TempDir())
	store := auth.NewTokenStoreWith(keychainfake.New(), staticProfileLister{})
	cfg := &cliconfig.MultiProfileConfig{}
	for _, id := range []string{"alice@example.test", "bob@example.test"} {
		p, err := ensureProfileWritable(cfg, store, commonCredFlags{olaresID: id}, "log in as", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		p.ClientID = "client-" + id
		if _, err := persistTokenAndProfile(cfg, store, p, &auth.Token{AccessToken: "expired"}, true); err != nil {
			t.Fatal(err)
		}
	}
	reloaded, err := cliconfig.LoadMultiProfileConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alice@example.test", "bob@example.test"} {
		p, err := ensureProfileWritable(reloaded, store, commonCredFlags{olaresID: id, name: "new alias"}, "log in as", time.Now())
		if err != nil || p.ClientID != "client-"+id {
			t.Error("profile lost its identity")
		}
	}
}
