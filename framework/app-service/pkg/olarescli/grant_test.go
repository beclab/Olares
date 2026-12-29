package olarescli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kubetesting "k8s.io/client-go/testing"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	testApp      = "lares"
	testOwner    = "alice"
	testOlaresID = "alice@olares.cn"
	testNS       = "lares-alice"
)

type fakeAuthelia struct {
	server            *httptest.Server
	minted            int
	claimed           int
	revoked           []string
	active            map[string]Grant
	deriveErr         bool
	revokeErr         bool
	loseIssueResponse bool
}

func newFakeAuthelia(t *testing.T) *fakeAuthelia {
	t.Helper()
	f := &fakeAuthelia{active: make(map[string]Grant)}
	mux := http.NewServeMux()
	mux.HandleFunc(credentialPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sa-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet {
			if r.URL.Query().Get("username") != testOwner {
				t.Errorf("unexpected username in list request")
			}
			list := make([]Grant, 0, len(f.active))
			for _, grant := range f.active {
				list = append(list, grant)
			}
			_ = json.NewEncoder(w).Encode(map[string][]Grant{"credentials": list})
			return
		}
		if f.deriveErr {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var body credentialRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Username != testOwner ||
			body.AppName != testApp || body.InstallationID == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.PreviousSID != "" {
			delete(f.active, body.PreviousSID)
			f.revoked = append(f.revoked, body.PreviousSID)
		}
		grant := Grant{Username: body.Username, ClientID: body.clientID(), ExpiresAt: "2036-01-01T00:00:00Z"}
		if body.RefreshToken != "" {
			if body.RefreshToken != "kept-token" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.claimed++
			grant.SID = "legacy-sid"
			f.active[grant.SID] = grant
			w.WriteHeader(http.StatusOK)
		} else {
			f.minted++
			grant.SID = fmt.Sprintf("sid-%d", f.minted)
			f.active[grant.SID] = grant
			grant.RefreshToken = "token-plaintext+" + body.Username
			if f.loseIssueResponse {
				f.loseIssueResponse = false
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusCreated)
		}
		_ = json.NewEncoder(w).Encode(grant)
	})
	mux.HandleFunc(credentialPath+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Query().Get("username") != testOwner ||
			r.Header.Get("Authorization") != "Bearer sa-token" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if f.revokeErr {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		sid := strings.TrimPrefix(r.URL.Path, credentialPath+"/")
		delete(f.active, sid)
		f.revoked = append(f.revoked, sid)
		w.WriteHeader(http.StatusNoContent)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func newStore(t *testing.T, authelia *fakeAuthelia, objects ...runtime.Object) (*Store, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset(objects...)
	cli := NewClient(&rest.Config{BearerToken: "sa-token"})
	cli.baseURL = authelia.server.URL
	return NewStore(client, cli), client
}

func credentialSecret(t *testing.T, client *fake.Clientset) *corev1.Secret {
	t.Helper()
	secret, err := client.CoreV1().Secrets(testNS).
		Get(context.Background(), CredentialSecretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("credential secret: %v", err)
	}
	return secret
}

func TestEnsureCredentialMintsOnce(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia)
	ctx := context.Background()

	first, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}

	// Install retries land here again; a second token would leave the first
	// one valid for a decade with nothing pointing at it.
	second, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatalf("EnsureCredential (retry): %v", err)
	}
	if authelia.minted != 1 {
		t.Errorf("minted %d grants, want 1", authelia.minted)
	}
	if first.RefreshToken != second.RefreshToken {
		t.Errorf("retry returned a different token: %q vs %q", first.RefreshToken, second.RefreshToken)
	}

	secret := credentialSecret(t, client)
	got := decodeCredentialFile(t, secret)
	if got.RefreshToken != "token-plaintext+alice" {
		t.Errorf("refresh_token = %q", got.RefreshToken)
	}
	if got.OlaresID != testOlaresID {
		t.Errorf("olaresId = %q, want %q", got.OlaresID, testOlaresID)
	}
	if got.AppName != testApp {
		t.Errorf("appName = %q, want %q", got.AppName, testApp)
	}
	if len(secret.Data) != 1 {
		t.Errorf("secret keys = %v, want only %s", keys(secret.Data), KeyCredentialFile)
	}
}

func TestEnsureCredentialReplacesIncompleteSecret(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      CredentialSecretName,
			Namespace: testNS,
		},
		Data: map[string][]byte{"username": []byte(testOwner)},
	})

	if _, err := store.EnsureCredential(context.Background(), testApp, testOwner, testOlaresID, testNS); err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}
	if authelia.minted != 1 {
		t.Fatalf("minted %d grants, want 1", authelia.minted)
	}
	if got := decodeCredentialFile(t, credentialSecret(t, client)).RefreshToken; got == "" {
		t.Error("the half-written secret was left without a token")
	}
}

// Rerunning EnsureCredential has to keep the existing grant when the Secret
// is complete — an upgrade must not mint a second decade-long token.
func TestEnsureCredentialKeepsCompleteSecret(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS},
		Data: map[string][]byte{
			KeyCredentialFile: []byte(`{"refreshToken":"kept-token","olaresId":"alice@olares.cn","appName":"lares"}`),
		},
	})

	grant, err := store.EnsureCredential(context.Background(), testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}
	if authelia.minted != 0 {
		t.Errorf("minted %d grants for an already-complete secret", authelia.minted)
	}
	if grant.RefreshToken != "kept-token" {
		t.Errorf("refresh_token = %q, want the existing one", grant.RefreshToken)
	}
	got := decodeCredentialFile(t, credentialSecret(t, client))
	if got.RefreshToken != "kept-token" {
		t.Errorf("secret refresh_token = %q", got.RefreshToken)
	}
	if got.OlaresID != testOlaresID {
		t.Errorf("olaresId = %q", got.OlaresID)
	}
	if got.AppName != testApp {
		t.Errorf("appName = %q", got.AppName)
	}
}

func TestReleaseRevokesAndDeletes(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia)
	ctx := context.Background()

	if _, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS); err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}

	if err := store.Release(ctx, testApp, testOwner, testNS); err != nil {
		t.Fatalf("Release: %v", err)
	}

	if len(authelia.revoked) != 1 || authelia.revoked[0] != "sid-1" {
		t.Errorf("revoked %v, want the original SID", authelia.revoked)
	}
	if _, err := client.CoreV1().Secrets(testNS).Get(ctx, CredentialSecretName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("credential secret survived uninstall: %v", err)
	}
}

// Uninstall runs for apps that never had a credential, and for apps whose
// teardown is being retried after it already succeeded.
func TestReleaseWithoutGrantIsQuiet(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, _ := newStore(t, authelia)

	if err := store.Release(context.Background(), testApp, testOwner, testNS); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if len(authelia.revoked) != 0 {
		t.Errorf("revoked %v for an app that has no grant", authelia.revoked)
	}
}

func TestEnsureCredentialSurfacesDeriveFailure(t *testing.T) {
	authelia := newFakeAuthelia(t)
	authelia.deriveErr = true
	store, client := newStore(t, authelia)

	if _, err := store.EnsureCredential(context.Background(), testApp, testOwner, testOlaresID, testNS); err == nil {
		t.Fatal("expected the derive failure to be reported")
	}
	secret := credentialSecret(t, client)
	if secret.Annotations[installationIDAnnotation] == "" || secret.Annotations[credentialSIDAnnotation] != "" ||
		len(secret.Data[KeyCredentialFile]) != 0 {
		t.Fatal("failed issue should leave only the reserved installation ID")
	}
}

func TestEnsureCredentialFillsMissingAppName(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS},
		Data: map[string][]byte{
			KeyCredentialFile: []byte(`{"refreshToken":"kept-token","olaresId":"alice@olares.cn"}`),
		},
	})

	grant, err := store.EnsureCredential(context.Background(), testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}
	if authelia.minted != 0 {
		t.Errorf("minted %d grants while filling appName", authelia.minted)
	}
	if grant.RefreshToken != "kept-token" || grant.AppName != testApp {
		t.Errorf("grant = %+v", grant)
	}
	got := decodeCredentialFile(t, credentialSecret(t, client))
	if got.RefreshToken != "kept-token" || got.OlaresID != testOlaresID || got.AppName != testApp {
		t.Errorf("credential.json = %+v", got)
	}
}

func TestEnsureCredentialReplacesEmptyToken(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS},
		Data: map[string][]byte{
			KeyCredentialFile: []byte(`{"refreshToken":"","olaresId":"alice@olares.cn"}`),
		},
	})

	grant, err := store.EnsureCredential(context.Background(), testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}
	if authelia.minted != 1 {
		t.Fatalf("minted %d grants, want 1 for an empty refresh_token", authelia.minted)
	}
	if grant.RefreshToken == "" {
		t.Error("re-derive left the refresh_token empty")
	}
	if got := decodeCredentialFile(t, credentialSecret(t, client)); got.RefreshToken == "" {
		t.Error("the secret still has an empty refresh_token")
	}
}

func TestEnsureCredentialIgnoresLegacyTokenKey(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS},
		Data: map[string][]byte{
			KeyCredentialFile: []byte(`{"refresh_token":"old-token","olaresId":"alice@olares.cn"}`),
		},
	})

	grant, err := store.EnsureCredential(context.Background(), testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatalf("EnsureCredential: %v", err)
	}
	if authelia.minted != 1 {
		t.Fatalf("minted %d grants, want 1 when the file only has refresh_token", authelia.minted)
	}
	if grant.RefreshToken == "old-token" {
		t.Error("kept the snake_case refresh_token instead of deriving a new grant")
	}
	got := decodeCredentialFile(t, credentialSecret(t, client))
	if got.RefreshToken == "old-token" || got.RefreshToken == "" {
		t.Errorf("credential.json = %+v", got)
	}
}

func decodeCredentialFile(t *testing.T, secret *corev1.Secret) struct {
	RefreshToken string `json:"refreshToken"`
	OlaresID     string `json:"olaresId"`
	AppName      string `json:"appName"`
} {
	t.Helper()
	var file struct {
		RefreshToken string `json:"refreshToken"`
		OlaresID     string `json:"olaresId"`
		AppName      string `json:"appName"`
	}
	raw := secret.Data[KeyCredentialFile]
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("credential.json: %v (%q)", err, raw)
	}
	return file
}

func keys(data map[string][]byte) []string {
	out := make([]string, 0, len(data))
	for k := range data {
		out = append(out, k)
	}
	return out
}

func TestEnsureCredentialRecoversLostIssueResponse(t *testing.T) {
	authelia := newFakeAuthelia(t)
	authelia.loseIssueResponse = true
	store, client := newStore(t, authelia)
	ctx := t.Context()
	if _, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS); err == nil {
		t.Fatal("expected lost issue response")
	}
	installationID := credentialSecret(t, client).Annotations[installationIDAnnotation]
	recovered, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatal(err)
	}
	secret := credentialSecret(t, client)
	if recovered.SID != "sid-2" || secret.Annotations[installationIDAnnotation] != installationID ||
		secret.Annotations[credentialSIDAnnotation] != recovered.SID || len(authelia.active) != 1 ||
		len(authelia.revoked) != 1 || authelia.revoked[0] != "sid-1" {
		t.Fatal("retry did not replace the original binding and preserve the installation")
	}
}

func TestReleaseDurablyRetriesOriginalSID(t *testing.T) {
	authelia := newFakeAuthelia(t)
	store, client := newStore(t, authelia)
	ctx := t.Context()
	old, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatal(err)
	}
	oldID := credentialSecret(t, client).Annotations[installationIDAnnotation]
	authelia.revokeErr = true
	if err := store.Release(ctx, testApp, testOwner, testNS); err != nil {
		t.Fatal(err)
	}
	records, err := client.CoreV1().ConfigMaps(credentialControllerNamespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(records.Items) != 1 {
		t.Fatalf("expected one durable revocation, got %v", err)
	}
	current, err := store.EnsureCredential(ctx, testApp, testOwner, testOlaresID, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if current.SID == old.SID || credentialSecret(t, client).Annotations[installationIDAnnotation] == oldID {
		t.Fatal("reinstall reused the previous installation")
	}
	authelia.revokeErr = false
	if err := store.retryRevocation(ctx, &records.Items[0]); err != nil {
		t.Fatal(err)
	}
	if len(authelia.active) != 1 || authelia.active[current.SID].SID != current.SID {
		t.Fatal("retry did not exclusively revoke the original SID")
	}
}

func TestCredentialClaimAndOrphanReconciliation(t *testing.T) {
	authelia := newFakeAuthelia(t)
	original := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS},
		Data: map[string][]byte{
			KeyCredentialFile: []byte(`{"refreshToken":"kept-token","olaresId":"alice@olares.cn","appName":"lares"}`),
		},
	}
	store, kube := newStore(t, authelia, original)
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := iamv1alpha2.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&appv1alpha1.ApplicationManager{
			ObjectMeta: metav1.ObjectMeta{Name: "lares-alice-lares"},
			Spec: appv1alpha1.ApplicationManagerSpec{
				AppName: testApp, AppNamespace: testNS, AppOwner: testOwner, Config: `{"LoginOlaresCLI":true}`,
			},
			Status: appv1alpha1.ApplicationManagerStatus{State: appv1alpha1.Running},
		},
		&iamv1alpha2.User{ObjectMeta: metav1.ObjectMeta{Name: testOwner}},
	).Build()
	authelia.active["unbound"] = Grant{SID: "unbound", Username: testOwner}
	if err := store.reconcile(t.Context(), reader); err != nil {
		t.Fatal(err)
	}
	current := credentialSecret(t, kube)
	clientID := authelia.active["legacy-sid"].ClientID
	if authelia.claimed != 1 || current.Annotations[credentialSIDAnnotation] != "legacy-sid" ||
		clientID == "" || current.Annotations[clientIDAnnotation] != clientID ||
		!bytes.Equal(current.Data[KeyCredentialFile], original.Data[KeyCredentialFile]) {
		t.Fatal("upgrade did not preserve the credential file and save the original SID and client ID")
	}
	if len(authelia.revoked) != 1 || authelia.revoked[0] != "unbound" {
		t.Fatalf("unexpected revoked SIDs: %v", authelia.revoked)
	}

	delete(current.Annotations, clientIDAnnotation)
	if _, err := kube.CoreV1().Secrets(testNS).Update(t.Context(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := store.reconcile(t.Context(), reader); err != nil {
		t.Fatal(err)
	}
	current = credentialSecret(t, kube)
	if authelia.claimed != 1 || current.Annotations[clientIDAnnotation] != clientID ||
		current.Annotations[credentialSIDAnnotation] != "legacy-sid" ||
		!bytes.Equal(current.Data[KeyCredentialFile], original.Data[KeyCredentialFile]) {
		t.Fatal("reconciliation did not backfill the client ID without reclaiming or replacing the credential")
	}
	current.Data[KeyCredentialFile] = nil
	if _, err := kube.CoreV1().Secrets(testNS).Update(t.Context(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	authelia.active["new-orphan"] = Grant{SID: "new-orphan", Username: testOwner}
	if err := store.reconcile(t.Context(), reader); err != nil {
		t.Fatal(err)
	}
	status, err := kube.CoreV1().ConfigMaps(credentialControllerNamespace).Get(t.Context(), ClaimStatusName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(authelia.revoked) != 1 || status.Data["complete"] != "false" || status.Data["pending"] != "1" {
		t.Fatal("an incomplete Secret did not stop orphan reconciliation")
	}
}

func TestOrphanReconciliationRechecksSecretBeforeRevoking(t *testing.T) {
	const sid, orphan, installation = "linked-after-scan", "orphan", "install-id"
	authelia := newFakeAuthelia(t)
	input := credentialRequest{Username: testOwner, AppName: testApp, InstallationID: installation}
	authelia.active[sid] = Grant{SID: sid, Username: testOwner, ClientID: input.clientID()}
	authelia.active[orphan] = Grant{SID: orphan, Username: testOwner}
	store, kube := newStore(t, authelia)
	scheme := runtime.NewScheme()
	if err := appv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := ctrlfake.NewClientBuilder().WithScheme(scheme).Build()
	app := &appv1alpha1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: "lares-alice-lares"},
		Spec: appv1alpha1.ApplicationManagerSpec{
			AppName: testApp, AppNamespace: testNS, AppOwner: testOwner, Config: `{"LoginOlaresCLI":true}`,
		},
		Status: appv1alpha1.ApplicationManagerStatus{State: appv1alpha1.Running},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: CredentialSecretName, Namespace: testNS, Annotations: map[string]string{
			installationIDAnnotation: installation, credentialSIDAnnotation: sid,
		}},
		Data: map[string][]byte{KeyCredentialFile: []byte(`{"refreshToken":"kept-token","olaresId":"alice@olares.cn","appName":"lares"}`)},
	}
	firstScan := true
	kube.PrependReactor("list", "secrets", func(kubetesting.Action) (bool, runtime.Object, error) {
		if !firstScan {
			return false, nil, nil
		}
		firstScan = false
		if err := reader.Create(t.Context(), app); err != nil {
			return true, nil, err
		}
		if err := kube.Tracker().Add(secret); err != nil {
			return true, nil, err
		}
		// The install only appears in a new scan, after the original list snapshot was taken.
		return true, &corev1.SecretList{}, nil
	})
	for range 2 {
		if err := store.reconcileOrphans(t.Context(), reader, testOwner); err != nil {
			t.Fatal(err)
		}
	}
	if len(authelia.revoked) != 1 || authelia.revoked[0] != orphan {
		t.Fatalf("expected only the orphan to be revoked, got %v", authelia.revoked)
	}
}
