package prometheus

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetClusterMetrics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" || r.FormValue("query") == "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected metrics request")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"alice"},"value":[1,"3"]}]}}`)
	}))
	defer srv.Close()
	p, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ms := p.GetNamedMetrics(t.Context(), []string{"namespaces_cpu_usage", "namespaces_memory_usage"}, time.Now(), QueryOptions{Level: LevelCluster})
	if len(ms) != 2 {
		t.Fatal("missing series")
	}
	for _, m := range ms {
		got := GetSortedNamespaceMetrics(&m)
		if m.Error != "" || len(got) != 1 || got[0].Namespace != "alice" || got[0].Value != 3 {
			t.Fatal("invalid metric response")
		}
	}
}
