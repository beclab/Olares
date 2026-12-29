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

const bindingPath = "/bfl/settings/v1alpha1/binding-zone"
const vaultPeer = "bfl-vault.os-framework.serviceaccount.identity.os-mesh.cluster.local"

func needsBindingCheck(r *http.Request) bool {
	return path.Clean(r.URL.Path) == bindingPath || r.Header.Get("L5d-Client-Id") == vaultPeer
}

// LLDAP signs username, iat and exp with HS512. It has no tenant UID claim.
// The protected enrollment and live User must agree before accepting the token.
func bindingIssued(r *http.Request, owner string, key []byte) (time.Time, bool) {
	single := func(name string) string {
		v := r.Header.Values(name)
		if len(v) != 1 || strings.ContainsAny(v[0], ",\r\n") {
			return ""
		}
		return v[0]
	}
	if len(key) == 0 || owner == "" || r.Method != "POST" || r.URL.EscapedPath() != bindingPath || r.URL.RawQuery != "" || r.URL.ForceQuery || single("L5d-Client-Id") != vaultPeer || single(constants.HeaderBflUserKey) != owner {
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

func (s *APIServer) authorizeBinding(r *http.Request) bool {
	owner := constants.Username
	issued, ok := bindingIssued(r, owner, constants.KubeSphereJwtKey)
	if !ok || constants.Namespace != "user-space-"+owner {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var user iam.User
	if err := s.kubeClient.CtrlClient().Get(ctx, client.ObjectKey{Name: owner}, &user); err != nil || user.UID == "" || user.DeletionTimestamp != nil || user.CreationTimestamp.IsZero() || issued.Before(user.CreationTimestamp.Time) || user.Annotations[constants.UserTerminusWizardStatus] != string(constants.WaitActivateVault) {
		return false
	}
	k := s.kubeClient.Kubernetes().CoreV1()
	ns, err := k.Namespaces().Get(ctx, constants.Namespace, meta.GetOptions{})
	if err != nil || ns.UID == "" || ns.Status.Phase != "Active" || ns.Labels["bytetrade.io/ns-type"] != "user-space" || ns.DeletionTimestamp != nil || ns.Labels["bytetrade.io/ns-owner"] != owner {
		return false
	}
	pin, err := k.ConfigMaps("os-app-access").Get(ctx, "entry-"+ns.Name, meta.GetOptions{})
	return err == nil && pin.UID != "" && pin.DeletionTimestamp == nil && pin.Annotations["access.olares.io/namespace-uid"] == string(ns.UID) && pin.Annotations["access.olares.io/owner-uid"] == string(user.UID)
}
