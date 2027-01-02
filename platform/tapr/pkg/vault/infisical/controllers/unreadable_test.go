package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	infisical_crypto "bytetrade.io/web3os/tapr/pkg/vault/infisical/crypto"
)

func TestListReportsUnreadableSecrets(t *testing.T) {
	key, other := strings.Repeat("k", 32), strings.Repeat("o", 32)
	entry := func(name, nameKey, value, valueKey string) map[string]any {
		e := map[string]any{}
		for field, v := range map[string][2]string{"secretKey": {name, nameKey}, "secretValue": {value, valueKey}} {
			text, iv, tag, err := infisical_crypto.Encrypt(v[0], v[1])
			if err != nil {
				t.Fatal(err)
			}
			e[field+"Ciphertext"], e[field+"IV"], e[field+"Tag"] = text, iv, tag
		}
		return e
	}
	short, missing := entry("short", key, "v", key), entry("missing", key, "v", key)
	short["secretValueIV"], missing["secretValueTag"] = "AAAA", nil
	entries := []map[string]any{entry("good", key, "v", key), entry("bad", key, "v", other), entry("hidden", other, "v", key), short, missing}

	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"secrets": entries})
	}))
	defer server.Close()
	defer func(old string) { infisical.InfisicalAddr = old }(infisical.InfisicalAddr)
	infisical.InfisicalAddr = server.URL

	got, err := (&secretClient{}).ListSecretInWorkspace("", "w", key, "", true)
	want := []plainSecret{{"good", "v", false}, {"bad", "", true}, {"", "", true}, {"short", "", true}, {"missing", "", true}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := (&secretClient{}).ListSecretInWorkspace("", "w", key, "", false); err == nil {
		t.Fatal("a damaged entry was dropped without notice")
	}
	status = http.StatusForbidden
	if _, err := (&secretClient{}).ListSecretInWorkspace("", "w", key, "", true); err == nil {
		t.Fatal("a refused list looks empty")
	}
}
