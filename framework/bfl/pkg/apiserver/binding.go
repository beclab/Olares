package apiserver

import (
	"context"
	"net/http"
	"path"
	"strings"
	"time"

	"bytetrade.io/web3os/bfl/pkg/constants"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/golang-jwt/jwt/v5"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const vaultInfoPath = "/bfl/info/v1/olares-info"
const bindingPath = "/bfl/settings/v1alpha1/binding-zone"
const vaultPeer = "bfl-vault.os-framework.serviceaccount.identity.os-mesh.cluster.local"

func needsVaultCheck(r *http.Request) bool {
	if path.Clean(r.URL.Path) == bindingPath {
		return true
	}
	peers := r.Header.Values("L5d-Client-Id")
	return len(peers) > 1 || len(peers) == 1 && (peers[0] == vaultPeer || strings.Contains(peers[0], ","))
}

// LLDAP signs username, iat and exp with HS512. It has no tenant UID claim.
// The protected enrollment and live User must agree before accepting the token.
func vaultTokenIssued(r *http.Request, owner string, key []byte) (time.Time, bool) {
	single := func(name string) string {
		v := r.Header.Values(name)
		if len(v) != 1 || strings.ContainsAny(v[0], ",\r\n") {
			return ""
		}
		return v[0]
	}
	read := r.Method == http.MethodGet && r.URL.EscapedPath() == vaultInfoPath
	bind := r.Method == http.MethodPost && r.URL.EscapedPath() == bindingPath
	if (!read && !bind) || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		len(key) == 0 || owner == "" || single("L5d-Client-Id") != vaultPeer || single(constants.HeaderBflUserKey) != owner {
		return time.Time{}, false
	}
	for k := range r.Header {
		if strings.EqualFold(k, "Cookie") || strings.Contains(k, "_") || strings.EqualFold(k, "X-HTTP-Method-Override") || strings.EqualFold(k, "Authorization") {
			return time.Time{}, false
		}
	}
	claims := struct {
		jwt.RegisteredClaims
		Username string `json:"username"`
	}{}
	tok, err := jwt.ParseWithClaims(single(constants.UserAuthorizationTokenKey), &claims, func(*jwt.Token) (any, error) { return key, nil }, jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithValidMethods([]string{"HS512"}))
	if err != nil || !tok.Valid || claims.Username != owner || claims.IssuedAt == nil || !claims.IssuedAt.Before(claims.ExpiresAt.Time) {
		return time.Time{}, false
	}
	return claims.IssuedAt.Time, true
}

func (s *APIServer) vaultUser(r *http.Request) *iam.User {
	owner := constants.Username
	issued, ok := vaultTokenIssued(r, owner, constants.KubeSphereJwtKey)
	if !ok || constants.Namespace != "user-space-"+owner {
		return nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var user iam.User
	if err := s.kubeClient.CtrlClient().Get(ctx, client.ObjectKey{Name: owner}, &user); err != nil || user.UID == "" || user.DeletionTimestamp != nil || user.CreationTimestamp.IsZero() || issued.Before(user.CreationTimestamp.Time) {
		return nil
	}
	// A fresh User has no wizard-status. Never treat a previously bound
	// identity as new if its status was lost.
	if r.Method == http.MethodPost {
		status, set := user.Annotations[constants.UserTerminusWizardStatus]
		if (set && status != string(constants.WaitActivateVault)) ||
			user.Annotations[constants.UserCertManagerDID] != "" || user.Annotations[constants.UserCertManagerJWSToken] != "" {
			return nil
		}
	}
	k := s.kubeClient.Kubernetes().CoreV1()
	ns, err := k.Namespaces().Get(ctx, constants.Namespace, meta.GetOptions{})
	if err != nil || ns.UID == "" || ns.Status.Phase != "Active" || ns.Labels["bytetrade.io/ns-type"] != "user-space" || ns.DeletionTimestamp != nil || ns.Labels["bytetrade.io/ns-owner"] != owner {
		return nil
	}
	pin, err := k.ConfigMaps("os-app-access").Get(ctx, "entry-"+ns.Name, meta.GetOptions{})
	if err != nil || pin.UID == "" || pin.DeletionTimestamp != nil ||
		pin.Annotations["access.olares.io/namespace-uid"] != string(ns.UID) ||
		pin.Annotations["access.olares.io/owner-uid"] != string(user.UID) {
		return nil
	}
	return &user
}
