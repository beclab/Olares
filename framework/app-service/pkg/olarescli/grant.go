package olarescli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

const (
	// CredentialSecretName is the Secret the pod webhook mounts. It lives in
	// the app's own namespace; uninstall revokes by presenting the same
	// refresh_token that the mount exposes.
	CredentialSecretName = "olares-cli-credential"

	// CredentialMountPath is where the Secret is mounted, read-only.
	CredentialMountPath = "/olares/credentials"
	// CacheMountPath is a writable emptyDir next to it: olares-cli needs
	// somewhere to keep refreshed access tokens, and the credential mount is
	// read-only and owned by the platform.
	CacheMountPath = "/olares/cache"

	// KeyCredentialFile is the only file under the mount: a JSON document
	// with refreshToken, olaresId, and appName.
	KeyCredentialFile = "credential.json"

	// managedByLabel marks the Secret so an operator can tell at a glance
	// which credentials the platform minted.
	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "app-service"
	appLabel       = "applications.app.bytetrade.io/name"
)

// Store reads and writes the credential Secret that backs a grant.
type Store struct {
	client kubernetes.Interface
	cli    *Client
}

func NewStore(client kubernetes.Interface, cli *Client) *Store {
	return &Store{client: client, cli: cli}
}

// EnsureCredential returns the app's existing grant Secret, minting one if
// there is none. The Secret is written into the app's own namespace so the
// pod webhook can mount it directly.
//
// Reusing the existing grant matters: install is a retry path, and a fresh
// token on every attempt would leave the earlier ones valid for a decade with
// nothing left pointing at them.
func (s *Store) EnsureCredential(ctx context.Context, app, owner, olaresID, appNamespace string) (*Grant, error) {
	app = strings.TrimSpace(app)
	olaresID = strings.TrimSpace(olaresID)
	if app == "" {
		return nil, fmt.Errorf("olares-cli credential: empty appName")
	}
	if olaresID == "" {
		return nil, fmt.Errorf("olares-cli credential: empty olaresId for user %s", owner)
	}

	secrets := s.client.CoreV1().Secrets(appNamespace)

	existing, err := secrets.Get(ctx, CredentialSecretName, metav1.GetOptions{})
	replaceIncomplete := false
	if err == nil {
		if grant, ok := grantFromSecret(existing); ok {
			label := existing.Labels[appLabel]
			if grant.OlaresID != olaresID || (grant.AppName != "" && grant.AppName != app) || (label != "" && label != app) {
				return nil, fmt.Errorf("olares-cli credential belongs to a different tenant or application")
			}
			if grant.AppName == "" {
				// Backfill the legacy file in place, preserving the existing grant,
				// unrelated data and the resource version read above.
				grant.AppName = app
				raw, err := encodeCredentialFile(grant)
				if err != nil {
					return nil, err
				}
				existing.Data[KeyCredentialFile] = raw
				if _, err = secrets.Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
					return nil, err
				}
			}
			return grant, nil
		}
		klog.Warningf("olares-cli credential secret %s/%s is incomplete, re-deriving",
			appNamespace, CredentialSecretName)
		replaceIncomplete = true
	} else if !apierrors.IsNotFound(err) {
		return nil, err
	}

	grant, err := s.cli.Derive(ctx, owner, fmt.Sprintf("app:%s:%s", app, owner))
	if err != nil {
		return nil, err
	}
	grant.OlaresID = olaresID
	grant.AppName = app

	if err = s.writeSecret(ctx, existing, app, appNamespace, grant, replaceIncomplete); err != nil {
		s.revokeQuietly(ctx, grant.RefreshToken)
		return nil, err
	}
	return grant, nil
}

func (s *Store) writeSecret(ctx context.Context, existing *corev1.Secret, app, appNamespace string, grant *Grant, update bool) error {
	raw, err := encodeCredentialFile(grant)
	if err != nil {
		return err
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      CredentialSecretName,
			Namespace: appNamespace,
			Labels: map[string]string{
				managedByLabel: managedByValue,
				appLabel:       app,
			},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			KeyCredentialFile: raw,
		},
	}

	secrets := s.client.CoreV1().Secrets(appNamespace)
	if update {
		secret.ObjectMeta.ResourceVersion = existing.ResourceVersion
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
		return err
	}

	// A concurrent creator owns the stored credential. Let the caller revoke
	// our unused grant and retry against the winning resource version.
	_, err = secrets.Create(ctx, secret, metav1.CreateOptions{})
	return err
}

// LoadCredential reads the app's credential Secret. A missing Secret is not
// an error: uninstall runs for apps that never had a grant.
func (s *Store) LoadCredential(ctx context.Context, appNamespace string) (*Grant, bool, error) {
	secret, err := s.client.CoreV1().Secrets(appNamespace).
		Get(ctx, CredentialSecretName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	grant, ok := grantFromSecret(secret)
	if !ok || grant.AppName == "" {
		return nil, false, fmt.Errorf("olares-cli credential secret %s/%s is incomplete",
			secret.Namespace, secret.Name)
	}
	return grant, true, nil
}

// Release preserves the revocation handle on failure. A concurrent reinstall
// must not lose its Secret when an older revocation completes.
func (s *Store) Release(ctx context.Context, app, owner, appNamespace string) error {
	if appNamespace == "" {
		return nil
	}
	api := s.client.CoreV1().Secrets(appNamespace)
	secret, err := api.Get(ctx, CredentialSecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	grant, ok := grantFromSecret(secret)
	if !ok || grant.AppName != app || app == "" || owner == "" ||
		strings.SplitN(grant.OlaresID, "@", 2)[0] != owner ||
		(secret.Labels[appLabel] != "" && secret.Labels[appLabel] != app) {
		return fmt.Errorf("cannot verify credential ownership")
	}
	if err := s.cli.Revoke(ctx, grant.RefreshToken); err != nil {
		return err
	}
	err = api.Delete(ctx, CredentialSecretName, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{
		UID: &secret.UID, ResourceVersion: &secret.ResourceVersion,
	}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *Store) revokeQuietly(ctx context.Context, refreshToken string) {
	if err := s.cli.Revoke(ctx, refreshToken); err != nil {
		klog.Errorf("Failed to revoke orphaned olares-cli grant: %v", err)
	}
}

func encodeCredentialFile(grant *Grant) ([]byte, error) {
	return json.Marshal(struct {
		RefreshToken string `json:"refreshToken"`
		OlaresID     string `json:"olaresId"`
		AppName      string `json:"appName"`
	}{
		RefreshToken: grant.RefreshToken,
		OlaresID:     grant.OlaresID,
		AppName:      grant.AppName,
	})
}

func grantFromSecret(secret *corev1.Secret) (*Grant, bool) {
	raw, ok := secret.Data[KeyCredentialFile]
	if !ok {
		return nil, false
	}
	var file struct {
		RefreshToken string `json:"refreshToken"`
		OlaresID     string `json:"olaresId"`
		AppName      string `json:"appName"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, false
	}
	token := file.RefreshToken
	if token == "" {
		return nil, false
	}
	if file.OlaresID == "" {
		return nil, false
	}
	return &Grant{
		RefreshToken: token,
		OlaresID:     file.OlaresID,
		AppName:      strings.TrimSpace(file.AppName),
	}, true
}
