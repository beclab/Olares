package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/rest"
)

func TestSecretRoutesRejectAmbiguousWorkspaceBeforeResolvingUser(t *testing.T) {
	server := &Server{KubeConfig: &rest.Config{Host: "http://127.0.0.1:1"}}
	app := server.router()
	for _, path := range []string{"ListSecret", "RetrieveSecret", "CreateSecret", "UpdateSecret", "DeleteSecret"} {
		for _, tc := range []struct {
			query      string
			http, code int
		}{
			{"workspace=settings", 200, 401}, {"workspace=dashboard", 200, 401}, {"workspace=settings&workspace=dashboard", 400, 400},
			{"workspace=dashboard&work%73pace=settings", 400, 400}, {"workspace=settings&workspace=settings", 400, 400},
		} {
			t.Run(path+"/"+tc.query, func(t *testing.T) {
				res, err := app.Test(httptest.NewRequest("POST", "/"+path+"?"+tc.query, nil))
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				var envelope struct{ Code int }
				if err := json.NewDecoder(res.Body).Decode(&envelope); err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != tc.http || envelope.Code != tc.code {
					t.Fatalf("HTTP %d, business code %d", res.StatusCode, envelope.Code)
				}
			})
		}
	}
}

// A missing bootstrap credential must stop before any database connection.
func TestVaultInitRequiresDatabaseCredential(t *testing.T) {
	kube := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/namespaces/os-protected/secrets/infisical-postgres" {
			t.Errorf("unexpected credential lookup: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer kube.Close()
	s := &Server{KubeConfig: &rest.Config{Host: kube.URL}}
	if s.Init() == nil {
		t.Fatal("initialized without credential")
	}
}
