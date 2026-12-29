package olarescli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	// CredentialSecretName is the Secret the pod webhook mounts. It lives in
	// the app's own namespace.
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

	installationIDAnnotation = "bytetrade.io/installation-id"
	credentialSIDAnnotation  = "bytetrade.io/credential-sid"
	clientIDAnnotation       = "bytetrade.io/client_id"
)

// The StatefulSet has one app-service replica. Coordinate credential writes,
// revocation and orphan scans across all Store instances in that replica.
var credentialOperations sync.Mutex

type Store struct {
	client kubernetes.Interface
	cli    *Client
}

func NewStore(client kubernetes.Interface, cli *Client) *Store {
	return &Store{client: client, cli: cli}
}

func credentialIdentity(app, owner, olaresID string) bool {
	username, domain, ok := strings.Cut(olaresID, "@")
	return len(validation.IsDNS1123Subdomain(app)) == 0 && len(validation.IsDNS1123Subdomain(owner)) == 0 &&
		ok && username == owner && domain != ""
}

func (s *Store) EnsureCredential(ctx context.Context, app, owner, olaresID, namespace string) (*Grant, error) {
	if !credentialIdentity(app, owner, olaresID) {
		return nil, fmt.Errorf("invalid application or owner identity for application credential")
	}
	credentialOperations.Lock()
	defer credentialOperations.Unlock()

	secret, err := s.installationSecret(ctx, namespace, app)
	if err != nil {
		return nil, err
	}
	input := credentialRequest{Username: owner, AppName: app, InstallationID: secret.Annotations[installationIDAnnotation]}
	stored, complete := grantFromSecret(secret)
	if complete && ((stored.AppName != "" && stored.AppName != app) || !credentialIdentity(app, owner, stored.OlaresID)) {
		return nil, fmt.Errorf("credential Secret does not belong to this application and owner")
	}
	active, err := s.cli.list(ctx, owner)
	if err != nil {
		return nil, err
	}
	bound, err := findInstallation(active, input, secret.Annotations[credentialSIDAnnotation])
	if err != nil {
		return nil, err
	}
	if complete && stored.SID == "" {
		// The active install request supplies the name for old files missing it.
		// Authelia still checks the original credential before it can be kept.
		claimed, err := s.claim(ctx, secret, input, stored)
		if err == nil || bound != "" || !expiredLegacyCredential(err) {
			return claimed, err
		}
	}
	if complete && stored.SID != "" && stored.SID == bound {
		stored.ClientID = input.clientID()
		raw := secret.Data[KeyCredentialFile]
		missingAppName := stored.AppName == ""
		if missingAppName {
			stored.AppName = app
			raw, err = encodeCredentialFile(stored)
			if err != nil {
				return nil, err
			}
		}
		if missingAppName || secret.Annotations[clientIDAnnotation] != stored.ClientID {
			if err := s.saveCredential(ctx, secret, app, stored.SID, stored.ClientID, raw); err != nil {
				return nil, err
			}
		}
		return stored, nil
	}

	// A live binding without a usable Secret can be left by an interrupted
	// issue or write. Replace it through Authelia so only one SID remains valid.
	input.PreviousSID = bound
	issued, err := s.cli.submit(ctx, input)
	if err != nil {
		return nil, err
	}
	issued.OlaresID, issued.AppName = olaresID, app
	raw, err := encodeCredentialFile(issued)
	if err != nil {
		return nil, err
	}
	if err := s.saveCredential(ctx, secret, app, issued.SID, issued.ClientID, raw); err != nil {
		// A timed-out Secret update can have committed. The next attempt
		// checks both the stored Secret and the active installation binding.
		return nil, err
	}
	return issued, nil
}

func expiredLegacyCredential(err error) bool {
	var status *credentialAPIError
	return errors.As(err, &status) && status.Status == http.StatusNotFound
}

func findInstallation(active []Grant, input credentialRequest, storedSID string) (string, error) {
	var bound string
	for _, grant := range active {
		if grant.SID == storedSID && grant.ClientID != input.clientID() {
			return "", fmt.Errorf("stored SID belongs to a different application installation")
		}
		if grant.ClientID == input.clientID() {
			if bound != "" {
				return "", fmt.Errorf("multiple credentials are bound to this application installation")
			}
			bound = grant.SID
		}
	}
	return bound, nil
}

func (s *Store) installationSecret(ctx context.Context, namespace, app string) (*corev1.Secret, error) {
	secrets := s.client.CoreV1().Secrets(namespace)
	var secret *corev1.Secret
	err := retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		var err error
		secret, err = secrets.Get(ctx, CredentialSecretName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			secret, err = secrets.Create(ctx, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name: CredentialSecretName, Namespace: namespace,
					Labels:      map[string]string{managedByLabel: managedByValue, appLabel: app},
					Annotations: map[string]string{installationIDAnnotation: uuid.NewString()},
				},
				Type: corev1.SecretTypeOpaque,
			}, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		if !secret.DeletionTimestamp.IsZero() || (secret.Labels[appLabel] != "" && secret.Labels[appLabel] != app) {
			return fmt.Errorf("credential Secret cannot be used by this installation")
		}
		if id := secret.Annotations[installationIDAnnotation]; id != "" {
			if len(validation.IsDNS1123Label(id)) != 0 {
				return fmt.Errorf("credential Secret has an invalid installation identifier")
			}
			return nil
		}
		if secret.Annotations == nil {
			secret.Annotations = make(map[string]string)
		}
		secret.Annotations[installationIDAnnotation] = uuid.NewString()
		secret, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
		return err
	})
	return secret, err
}

func (s *Store) claim(ctx context.Context, secret *corev1.Secret, input credentialRequest, stored *Grant) (*Grant, error) {
	input.RefreshToken = stored.RefreshToken
	claimed, err := s.cli.submit(ctx, input)
	if err != nil {
		return nil, err
	}
	raw := secret.Data[KeyCredentialFile]
	if stored.AppName == "" {
		stored.AppName = input.AppName
		raw, err = encodeCredentialFile(stored)
		if err != nil {
			return nil, err
		}
	}
	if err := s.saveCredential(ctx, secret, input.AppName, claimed.SID, claimed.ClientID, raw); err != nil {
		return nil, err
	}
	claimed.OlaresID, claimed.AppName, claimed.RefreshToken = stored.OlaresID, stored.AppName, stored.RefreshToken
	return claimed, nil
}

func (s *Store) saveCredential(ctx context.Context, before *corev1.Secret, app, sid, clientID string, raw []byte) error {
	secrets := s.client.CoreV1().Secrets(before.Namespace)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		secret, err := secrets.Get(ctx, before.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if secret.UID != before.UID || !secret.DeletionTimestamp.IsZero() ||
			secret.Annotations[installationIDAnnotation] != before.Annotations[installationIDAnnotation] {
			return fmt.Errorf("application credential Secret installation changed")
		}
		if secret.Annotations[credentialSIDAnnotation] == sid && secret.Annotations[clientIDAnnotation] == clientID &&
			bytes.Equal(secret.Data[KeyCredentialFile], raw) {
			return nil
		}
		if secret.Annotations[credentialSIDAnnotation] != before.Annotations[credentialSIDAnnotation] ||
			secret.Annotations[clientIDAnnotation] != before.Annotations[clientIDAnnotation] ||
			!bytes.Equal(secret.Data[KeyCredentialFile], before.Data[KeyCredentialFile]) {
			return fmt.Errorf("application credential Secret contents changed")
		}
		secret.Annotations[credentialSIDAnnotation] = sid
		secret.Annotations[clientIDAnnotation] = clientID
		if secret.Labels == nil {
			secret.Labels = make(map[string]string)
		}
		secret.Labels[managedByLabel], secret.Labels[appLabel] = managedByValue, app
		if secret.Data == nil {
			secret.Data = make(map[string][]byte)
		}
		secret.Data[KeyCredentialFile] = raw
		_, err = secrets.Update(ctx, secret, metav1.UpdateOptions{})
		return err
	})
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
		SID:          secret.Annotations[credentialSIDAnnotation],
		RefreshToken: token,
		OlaresID:     file.OlaresID,
		AppName:      strings.TrimSpace(file.AppName),
	}, true
}
