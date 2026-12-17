package tapr

import (
	"strings"
	"testing"
)

func TestMiddlewareResult(t *testing.T) {
	r := MiddlewareReq{App: "test", AppNamespace: "ns", Namespace: "os-platform", Middleware: TypeRedis}
	for _, tc := range []struct {
		status int
		body   string
	}{
		{401, "private"},
		{200, "private"},
		{200, `{"code":200,"data":null}`},
		{200, `{"code":403,"data":{"password":"private"}}`},
		{200, `{"code":200,"data":{"app":{"namespace":"other"},"password":"private"}}`},
		{200, `{"code":200,"data":{"namespace":"other","password":"private"}}`},
		{200, `{"code":200,"data":{"type":"another","password":"private"}}`},
	} {
		if got, err := middlewareResult(tc.status, []byte(tc.body), r); got != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unbound or sensitive result admitted")
		}
	}
	got, err := middlewareResult(200, []byte(`{"code":200,"data":{"app":{"namespace":"ns","name":"test"},"password":"fixture"}}`), r)
	if err != nil || got.Password != "fixture" {
		t.Fatal("valid middleware response rejected")
	}
	if err := Apply(&Middleware{}, nil, "test", "ns", "user-system-bob", "alice", nil); err == nil {
		t.Fatal("cross-tenant middleware accepted")
	}
}
