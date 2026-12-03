package systemenv

import (
	"context"
	"testing"

	"bytetrade.io/web3os/bfl/pkg/constants"
	"bytetrade.io/web3os/bfl/pkg/watchers"
)

func do(t *testing.T, s *Subscriber, action watchers.Action, obj map[string]interface{}) {
	t.Helper()
	if err := s.Do(context.Background(), &obj, action); err != nil {
		t.Fatal(err)
	}
}

func TestCertServiceOverride(t *testing.T) {
	origRemote, origCert := constants.OlaresRemoteService, constants.OlaresCertService
	t.Cleanup(func() {
		constants.OlaresRemoteService, constants.OlaresCertService = origRemote, origCert
		_ = constants.ReloadEnvDependantVars()
	})
	constants.OlaresCertService = ""
	s := &Subscriber{}

	do(t, s, watchers.ADD, map[string]interface{}{"envName": constants.EnvOlaresSystemRemoteService, "value": "https://remote.example"})
	do(t, s, watchers.ADD, map[string]interface{}{"envName": constants.EnvOlaresSystemCertService, "value": "http://10.0.0.1:39081"})

	want := map[string]string{
		"generate": "http://10.0.0.1:39081/cert/generate?name=%s",
		"status":   "http://10.0.0.1:39081/cert/status?name=%s",
		"download": "http://10.0.0.1:39081/cert/download?name=%s",
		"dns":      "https://remote.example/dns/op/adddnsrecord",
		"myip":     "https://remote.example/myip/ip",
	}
	check := func(step string) {
		t.Helper()
		got := map[string]string{
			"generate": constants.APIFormatCertGenerateRequest,
			"status":   constants.APIFormatCertGenerateStatus,
			"download": constants.APIFormatCertDownload,
			"dns":      constants.APIDNSAddRecord,
			"myip":     constants.APIMyExternalIP,
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: %s = %q, want %q", step, k, got[k], v)
			}
		}
	}
	check("override set")

	do(t, s, watchers.UPDATE, map[string]interface{}{"envName": constants.EnvOlaresSystemCertService, "value": ""})
	want["generate"] = "https://remote.example/cert/generate?name=%s"
	want["status"] = "https://remote.example/cert/status?name=%s"
	want["download"] = "https://remote.example/cert/download?name=%s"
	check("override cleared")

	do(t, s, watchers.UPDATE, map[string]interface{}{"envName": constants.EnvOlaresSystemCertService, "value": "http://10.0.0.1:39081"})
	do(t, s, watchers.DELETE, map[string]interface{}{"envName": constants.EnvOlaresSystemCertService, "value": "http://10.0.0.1:39081"})
	check("override deleted")
}
