package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClusterMetricsFailClosed(t *testing.T) {
	old := clusterMetricsEndpoint
	t.Cleanup(func() { clusterMetricsEndpoint = old })
	for _, values := range []string{"[]", `[{"metric":{},"value":[1,"NaN"]}]`, `[{"metric":{},"value":[1,"-1"]}]`, `[{"metric":{},"value":[1,"1"]},{"metric":{},"value":[2,"2"]}]`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				t.Error("unexpected bearer")
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":`+values+`}}`)
		}))
		clusterMetricsEndpoint = srv.URL
		got, err := getClusterMetrics(t.Context(), nil)
		srv.Close()
		if err == nil || got != nil {
			t.Error("invalid capacity sample accepted")
		}
	}
}
