package olarescli

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func TestCredentialUpgradeRejectsForeignIdentity(t *testing.T) {
	for _, g := range []*Grant{
		{RefreshToken: "fixture", OlaresID: "bob@example.test"},
		{RefreshToken: "fixture", OlaresID: testOlaresID, AppName: "other"},
	} {
		raw, err := encodeCredentialFile(g)
		if err != nil {
			t.Fatal(err)
		}
		remote := newFakeLLDAP(t)
		store, k := newStore(t, remote, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS}, Data: map[string][]byte{KeyCredentialFile: raw}})
		if got, err := store.EnsureCredential(t.Context(), testApp, testOwner, testOlaresID, testNS); got != nil || err == nil || remote.minted != 0 {
			t.Fatal("foreign credential used or replaced")
		}
		if string(credentialSecret(t, k).Data[KeyCredentialFile]) != string(raw) {
			t.Fatal("foreign credential modified")
		}
	}
}

func TestConcurrentCredentialCreationRevokesOnlyLosingGrant(t *testing.T) {
	remote := newFakeLLDAP(t)
	store, k := newStore(t, remote)
	k.PrependReactor("create", "secrets", func(a ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewAlreadyExists(a.GetResource().GroupResource(), CredentialSecretName)
	})
	if _, err := store.EnsureCredential(t.Context(), testApp, testOwner, testOlaresID, testNS); !apierrors.IsAlreadyExists(err) || len(remote.revoked) != 1 || remote.minted != 1 {
		t.Fatal("concurrent grant was not resolved safely")
	}
	for _, a := range k.Actions() {
		if a.GetVerb() == "update" {
			t.Fatal("attempt to overwrite the winner")
		}
	}
}

func TestCredentialTransportAndRevocation(t *testing.T) {
	var followed atomic.Bool
	foreign := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer foreign.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime-fixture" {
			t.Error("missing installer identity")
		}
		if strings.HasSuffix(r.URL.Path, "/revoke") {
			http.Error(w, "sensitive-body", http.StatusForbidden)
			return
		}
		http.Redirect(w, r, foreign.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	c := NewClient("runtime-fixture")
	c.baseURL = server.URL
	_, err := c.Derive(t.Context(), "alice", "test")
	require.Error(t, err)
	require.False(t, followed.Load())
	remote := newFakeLLDAP(t)
	store, k := newStore(t, remote)
	_, err = store.EnsureCredential(t.Context(), testApp, testOwner, testOlaresID, testNS)
	require.NoError(t, err)
	require.Error(t, store.Release(t.Context(), testApp, "bob", testNS))
	require.Empty(t, remote.revoked)
	store.cli = c
	err = store.Release(t.Context(), testApp, testOwner, testNS)
	require.ErrorContains(t, err, "403")
	require.NotContains(t, err.Error(), "sensitive-body")
	require.NotNil(t, credentialSecret(t, k))
}
