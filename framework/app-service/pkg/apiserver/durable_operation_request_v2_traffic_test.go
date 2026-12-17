package apiserver

import (
	"testing"
)

func TestDurableOperationRemovesLegacyCredential(t *testing.T) {
	a, _ := stampDurableOperationRequest(map[string]string{"bytetrade.io/token": "stale", "keep": "value"})
	if _, ok := a["bytetrade.io/token"]; ok || a["keep"] != "value" {
		t.Fatal("unexpected credential retention or lost metadata")
	}
	requireDurableRequestID(t, a)
}
