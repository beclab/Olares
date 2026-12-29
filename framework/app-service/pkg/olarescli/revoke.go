package olarescli

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
)

const (
	credentialControllerNamespace = "os-framework"
	pendingRevocationLabel        = "bytetrade.io/app-credential-revocation"
)

// Release records the original SID before uninstall can remove the namespace.
// A retry record contains no credential and survives a reinstall.
func (s *Store) Release(ctx context.Context, app, owner, namespace string) error {
	credentialOperations.Lock()
	defer credentialOperations.Unlock()

	secrets := s.client.CoreV1().Secrets(namespace)
	secret, err := secrets.Get(ctx, CredentialSecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if secret.Labels[appLabel] != "" && secret.Labels[appLabel] != app {
		return nil
	}
	stored, complete := grantFromSecret(secret)
	if complete && ((stored.AppName != "" && stored.AppName != app) || !credentialIdentity(app, owner, stored.OlaresID)) {
		return nil
	}
	if len(secret.Data[KeyCredentialFile]) != 0 && !complete && secret.Annotations[installationIDAnnotation] == "" {
		// An incomplete historical file is handled by reference reconciliation.
		klog.Warningf("Application credential Secret in namespace %s needs orphan reconciliation", namespace)
	}
	sid := secret.Annotations[credentialSIDAnnotation]
	if sid == "" && (complete || secret.Annotations[installationIDAnnotation] != "") {
		secret, err = s.installationSecret(ctx, namespace, app)
		if err != nil {
			return err
		}
		request := credentialRequest{Username: owner, AppName: app, InstallationID: secret.Annotations[installationIDAnnotation]}
		if complete {
			claimed, err := s.claim(ctx, secret, request, stored)
			if err != nil && !expiredLegacyCredential(err) {
				return err
			}
			if claimed != nil {
				sid = claimed.SID
				secret, err = secrets.Get(ctx, CredentialSecretName, metav1.GetOptions{})
				if err != nil {
					return err
				}
			}
		} else {
			active, err := s.cli.list(ctx, owner)
			if err != nil {
				return err
			}
			sid, err = findInstallation(active, request, "")
			if err != nil {
				return err
			}
		}
	}
	if sid != "" {
		input := credentialRequest{Username: owner, AppName: app, InstallationID: secret.Annotations[installationIDAnnotation]}
		pending, err := s.queueRevocation(ctx, input, sid)
		if err != nil {
			return err
		}
		if err := s.retryRevocation(ctx, pending); err != nil {
			klog.Warningf("Application credential revocation for %s in %s remains queued: %v", app, namespace, err)
		}
	}
	uid, version := secret.UID, secret.ResourceVersion
	err = secrets.Delete(ctx, secret.Name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version},
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (s *Store) queueRevocation(ctx context.Context, input credentialRequest, sid string) (*corev1.ConfigMap, error) {
	if len(validation.IsDNS1123Label(sid)) != 0 || len(validation.IsDNS1123Label(input.InstallationID)) != 0 {
		return nil, fmt.Errorf("cannot queue invalid application credential reference")
	}
	maps := s.client.CoreV1().ConfigMaps(credentialControllerNamespace)
	name := "olares-cli-revoke-" + sid
	record := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{pendingRevocationLabel: "true"}},
		Data:       map[string]string{"sid": sid, "username": input.Username, "client_id": input.clientID()},
	}
	existing, err := maps.Create(ctx, record, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		existing, err = maps.Get(ctx, name, metav1.GetOptions{})
		if err == nil && (existing.Data["sid"] != sid || existing.Data["username"] != input.Username ||
			existing.Data["client_id"] != input.clientID()) {
			return nil, fmt.Errorf("conflicting application credential revocation record")
		}
	}
	return existing, err
}

func (s *Store) retryRevocation(ctx context.Context, record *corev1.ConfigMap) error {
	username, sid, clientID := record.Data["username"], record.Data["sid"], record.Data["client_id"]
	if username == "" || sid == "" || !strings.HasPrefix(clientID, "app:") {
		return fmt.Errorf("incomplete application credential revocation record")
	}
	active, err := s.cli.list(ctx, username)
	if err != nil {
		return err
	}
	for _, grant := range active {
		if grant.SID == sid && grant.ClientID != clientID {
			return fmt.Errorf("revocation SID belongs to a different application installation")
		}
	}
	if err := s.cli.revoke(ctx, username, sid); err != nil {
		return err
	}
	uid := record.UID
	err = s.client.CoreV1().ConfigMaps(credentialControllerNamespace).Delete(ctx, record.Name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &uid},
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
