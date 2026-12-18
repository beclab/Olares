package app

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
)

func TestChartCredentialBoundary(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		for _, name := range []string{"Authorization", "l5d-require-id", constants.MarketUser, constants.MarketSource} {
			if r.Header.Get(name) != "" {
				t.Errorf("unexpected %s on external package", name)
			}
		}
		w.WriteHeader(200)
	}))
	defer other.Close()
	market := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("l5d-require-id") != "market-sa.os-framework.serviceaccount.identity.os-mesh.cluster.local" || r.Header.Get(constants.MarketUser) != "bob" {
			t.Error("missing pinned Market credentials")
		}
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer market.Close()
	previous := constants.CHART_REPO_URL
	constants.CHART_REPO_URL = market.URL
	defer func() { constants.CHART_REPO_URL = previous }()
	o := opts("notes")
	o.RepoURL, o.ChartOwner = market.URL, "bob"
	if _, err := fetchChartPackage(t.Context(), o, other.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := GetIndexAndDownloadChart(t.Context(), o); err == nil {
		t.Error("redirected index accepted")
	}
	for _, target := range []string{market.URL, "file:///untrusted", "http://user@example.test/chart"} {
		if _, err := fetchChartPackage(t.Context(), o, target); err == nil {
			t.Error("unsafe package accepted")
		}
	}
	if hits.Load() != 1 {
		t.Error("followed a cross-origin redirect")
	}
	o.RepoURL = other.URL
	c, err := chartClient(o, market.URL)
	if err != nil || c.Token != "" || c.Header.Get("l5d-require-id") != "" || c.Header.Get(constants.MarketUser) != "" {
		t.Error("external index acquired Market credentials")
	}
}

func TestExternalChartRedirect(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range []string{"Authorization", "l5d-require-id", constants.MarketUser, constants.MarketSource} {
			if r.Header.Get(name) != "" {
				t.Errorf("unexpected %s on redirected package", name)
			}
		}
		if r.URL.Path == "/stable" {
			http.Redirect(w, r, "/chart", http.StatusFound)
			return
		}
		hits.Add(1)
		w.Write([]byte("chart"))
	}))
	defer server.Close()
	o := opts("notes")
	o.RepoURL = server.URL
	data, err := fetchChartPackage(t.Context(), o, server.URL+"/stable")
	if err != nil || string(data) != "chart" || hits.Load() != 1 {
		t.Fatal("external repository redirect failed", err)
	}
}
