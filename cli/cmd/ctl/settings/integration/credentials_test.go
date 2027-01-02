package integration

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestPatchCookieSendsTheCurrentRevision(t *testing.T) {
	d := &fakeDoer{}
	d.enqueueEnvelope(credentialRecord{ID: "c_1", Kind: "cookie", Revision: 7})
	d.enqueueEnvelope(nil)
	if err := patchCookie(context.Background(), d, "c_1", map[string]any{"default": true}); err != nil {
		t.Fatal(err)
	}
	want := recordedCall{"PATCH", "/api/integration/cookies/c_1", map[string]any{"default": true, "revision": int64(7)}}
	if got := d.lastCall(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPatchCookieRefusesAnAccount(t *testing.T) {
	d := &fakeDoer{}
	d.enqueueEnvelope(credentialRecord{ID: "c_1", Kind: "oauth2"})
	if err := patchCookie(context.Background(), d, "c_1", map[string]any{"default": true}); err == nil {
		t.Fatal("an account has no default")
	}
	if len(d.calls) != 1 {
		t.Fatalf("nothing may be written: %+v", d.calls)
	}
}

func TestChangeGrant(t *testing.T) {
	grants := map[string]any{"grants": []credentialGrant{{
		Grantee: "service:search3", Revision: 3,
		Scopes: []string{}, Allowed: []string{"provider:google", "provider:dropbox"},
	}}}
	reset := func(g credentialGrant) []string { return g.Allowed }

	d := &fakeDoer{}
	d.enqueueEnvelope(grants)
	d.enqueueEnvelope(credentialGrant{})
	if err := changeGrant(context.Background(), d, "service:search3", reset); err != nil {
		t.Fatal(err)
	}
	want := recordedCall{"PUT", "/api/integration/grants/service:search3", map[string]any{
		"revision": int64(3), "scopes": []string{"provider:google", "provider:dropbox"},
	}}
	if got := d.lastCall(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	d = &fakeDoer{}
	d.enqueueEnvelope(grants)
	err := changeGrant(context.Background(), d, "service:nobody", reset)
	if err == nil || !strings.Contains(err.Error(), "service:search3") || len(d.calls) != 1 {
		t.Fatalf("an unknown service must be refused with the known ones: %v %+v", err, d.calls)
	}
}
