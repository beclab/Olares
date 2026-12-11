package hertz

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"integration/pkg/constant"
)

func TestTenantSettingsUseOnlyTheAuthorizedTenantAndSecret(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.URL.RequestURI() != "/RetrieveSecret?workspace=settings" || r.Header.Get("X-Bfl-User") != "alice" || r.Header.Get("Authorization") != "" || body["env"] != "prod" {
			t.Error("unexpected downstream credential scope")
		}
		value := "fixture-password"
		switch body["name"] {
		case "settings-backup-plan":
		case "integration-account:space:plan":
			value = `{"access_token":"fixture-access","userid":"id","refresh_token":"sensitive-fixture"}`
		default:
			t.Error("unexpected secret key")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"name": body["name"], "value": value}})
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	addr, port := constant.InfisicalAddr, constant.InfisicalPort
	constant.InfisicalAddr, constant.InfisicalPort = u.Scheme+"://"+u.Hostname(), u.Port()
	t.Cleanup(func() { constant.InfisicalAddr, constant.InfisicalPort = addr, port })
	const backup = "backup-cluster-view.os-framework.serviceaccount.identity.os-mesh.cluster.local"
	const bfl = "bytetrade-controller.user-space-alice.serviceaccount.identity.os-mesh.cluster.local"
	for _, tc := range []struct {
		op, peer, sa, tenant string
		granted              bool
		status               int
	}{
		{"space-account", bfl, "user-space-alice:bytetrade-controller", "alice", true, 200},
		{"backup-password", backup, "user-space-alice:backup-password-reader", "alice", true, 200},
		{"backup-password", backup, "user-space-alice:backup-password-reader", "bob", true, 403},
		{"space-account", bfl, "user-space-alice:bytetrade-controller", "bob", true, 403},
		{"space-account", backup, "user-space-alice:bytetrade-controller", "alice", true, 403},
		{"backup-password", bfl, "user-space-alice:backup-password-reader", "alice", true, 403},
		{"space-account", bfl, "user-space-alice:bytetrade-controller", "alice", false, 403},
		{"backup-password", backup, "user-space-alice:backup-password-reader", "alice", false, 403},
	} {
		before := calls
		h := server.New()
		access := &accessStub{allowed: tc.granted}
		registerNative(h, &reviewer{tokenStub{subject: "system:serviceaccount:" + tc.sa, valid: true}, access})
		path := "/native/tenant/" + tc.tenant + "/" + tc.op
		const body = `{"name":"plan","user":"bob","workspace":"other"}`
		r := ut.PerformRequest(h.Engine, "POST", path, &ut.Body{Body: strings.NewReader(body), Len: len(body)}, ut.Header{Key: "Content-Type", Value: "application/json"}, ut.Header{Key: "Authorization", Value: "Bearer fixture"}, ut.Header{Key: "l5d-client-id", Value: tc.peer}, ut.Header{Key: "X-Bfl-User", Value: "bob"})
		if r.Code != tc.status || (calls != before) != (r.Code == 200) {
			t.Fatalf("%s %s status %d downstream calls %d", tc.op, tc.tenant, r.Code, calls-before)
		}
		if r.Code == 200 {
			if access.seen.Spec.NonResourceAttributes.Path != "/olares/integration"+path || r.Header().Get("Cache-Control") != "no-store" || strings.Contains(r.Body.String(), "sensitive-fixture") {
				t.Fatal("credential scope or output incorrect")
			}
		}
	}
}
