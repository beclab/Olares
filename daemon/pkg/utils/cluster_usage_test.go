package utils

import "testing"

func TestParseInstantQuery(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       float64
		ok, fails  bool
	}{
		{"value", `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1.5,"42.5"]}]}}`, 42.5, true, false},
		{"no such series", `{"status":"success","data":{"resultType":"vector","result":[]}}`, 0, false, false},
		{"not a number", `{"status":"success","data":{"result":[{"value":[1,"NaN"]}]}}`, 0, false, false},
		{"refused", `{"status":"error","error":"bad query"}`, 0, false, true},
		{"not JSON", `<html>`, 0, false, true},
	} {
		got, ok, err := parseInstantQuery([]byte(tt.body))
		if got != tt.want || ok != tt.ok || (err != nil) != tt.fails {
			t.Errorf("%s: got %v, %v, %v", tt.name, got, ok, err)
		}
	}
}

func TestUsedWithoutTotalIsNotReported(t *testing.T) {
	if used, total := pairOf(map[string]float64{"used": 5}, "used", "total"); used != nil || total != nil {
		t.Fatalf("got %v of %v", used, total)
	}
}
