package market

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/beclab/Olares/cli/cmd/ctl/market/uninstall"
)

const dependentsRefusal = `{"success":false,"code":"app_has_dependents","message":"other apps depend on router: agent, chat (optional)","data":{"type":"appDependents","dependents":[
{"name":"agent","title":"Agent","owner":"bob","mandatory":true,"versionRange":">=1.0.0","state":"stopped"},
{"name":"chat","title":"Chat","owner":"alice","mandatory":false,"versionRange":"","state":"running"}]}}`

func TestDependentsRefusalIsExplainedAndConfirmed(t *testing.T) {
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		sent = append(sent, body)
		if body["ignoreDependents"] != true {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, dependentsRefusal)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"message":"ok"}`)
	}))
	defer srv.Close()
	mc := &MarketClient{httpClient: srv.Client(), baseURL: srv.URL}

	requests := map[string]func(ignore bool) error{
		"upgrade": func(ignore bool) error {
			_, err := mc.UpgradeApp(context.Background(), "router", "2.0.0", "market.olares", ignore)
			return err
		},
		"uninstall 1.12.5": func(ignore bool) error {
			method, path, body := uninstall.Build(false, "router", "market.olares", "", false, false, ignore)
			_, err := mc.doRequest(context.Background(), method, path, body)
			return err
		},
		"uninstall 1.12.6": func(ignore bool) error {
			method, path, body := uninstall.Build(true, "router", "market.olares", "", false, false, ignore)
			_, err := mc.doRequest(context.Background(), method, path, body)
			return err
		},
	}
	for name, send := range requests {
		t.Run(name, func(t *testing.T) {
			sent = nil
			err := explainDependents(send(false))
			if err == nil {
				t.Fatal("want the refusal")
			}
			for _, want := range []string{
				"HTTP 409",
				"agent (user bob, stopped): required dependency, version >=1.0.0",
				"chat (user alice, running): optional dependency\n",
				"--ignore-dependents",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict {
				t.Errorf("the API error is lost: %v", err)
			}
			if _, present := sent[0]["ignoreDependents"]; present {
				t.Error("an unconfirmed request must not carry ignoreDependents")
			}
			if err := send(true); err != nil {
				t.Errorf("confirmed request: %v", err)
			}
		})
	}
}

func TestExplainDependentsLeavesOtherErrorsAlone(t *testing.T) {
	for _, err := range []error{
		errors.New("network"),
		&APIError{StatusCode: http.StatusConflict, Code: "conflict", Message: "busy"},
	} {
		if got := explainDependents(err); got != err {
			t.Errorf("explainDependents(%v) = %v", err, got)
		}
	}
}
