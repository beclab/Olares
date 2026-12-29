package olarescli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const ClaimStatusName = "olares-cli-credential-claim"

func (s *Store) Run(ctx context.Context, reader client.Reader) error {
	wait.UntilWithContext(ctx, func(ctx context.Context) {
		if err := s.reconcile(ctx, reader); err != nil {
			klog.Warningf("Application credential reconciliation incomplete: %v", err)
		}
	}, time.Minute)
	return nil
}

func (s *Store) reconcile(ctx context.Context, reader client.Reader) error {
	options := metav1.ListOptions{LabelSelector: pendingRevocationLabel + "=true", Limit: 100}
	for {
		records, err := s.client.CoreV1().ConfigMaps(credentialControllerNamespace).List(ctx, options)
		if err != nil {
			return err
		}
		for _, record := range records.Items {
			credentialOperations.Lock()
			err := s.retryRevocation(ctx, &record)
			credentialOperations.Unlock()
			if err != nil {
				klog.Warningf("Application credential revocation %s remains pending: %v", record.Name, err)
			}
		}
		if records.Continue == "" {
			break
		}
		options.Continue = records.Continue
	}

	pending, err := s.claimExisting(ctx, reader)
	if statusErr := s.recordClaimStatus(ctx, pending, err == nil); statusErr != nil {
		return errors.Join(err, statusErr)
	}
	if err != nil || pending != 0 {
		return err
	}
	var users iamv1alpha2.UserList
	if err := reader.List(ctx, &users); err != nil {
		return err
	}
	for _, user := range users.Items {
		if !user.DeletionTimestamp.IsZero() {
			continue
		}
		if err := s.reconcileOrphans(ctx, reader, user.Name); err != nil {
			klog.Warningf("Application credential orphan reconciliation for %s skipped: %v", user.Name, err)
		}
	}
	return nil
}

func (s *Store) claimExisting(ctx context.Context, reader client.Reader) (int, error) {
	installations, err := applicationInstallations(ctx, reader)
	if err != nil {
		return 0, err
	}
	pending := 0
	seen := make(map[string]bool)
	err = s.scanSecrets(ctx, "", func(secret *corev1.Secret) {
		credentialOperations.Lock()
		defer credentialOperations.Unlock()

		app, err := installationForSecret(installations, secret)
		if err == nil {
			seen[app.Name] = true
			err = s.claimExistingSecret(ctx, app, secret)
		}
		if err != nil {
			pending++
			klog.Warningf("Application credential claim in namespace %s remains pending: %v", secret.Namespace, err)
		}
	})
	for _, apps := range installations {
		for _, app := range apps {
			if seen[app.Name] || (app.Status.State != appv1alpha1.Running && app.Status.State != appv1alpha1.Stopped) {
				continue
			}
			required, configErr := expectsCredential(app)
			if required || configErr != nil {
				pending++
				klog.Warningf("Application %s is missing a verifiable application credential Secret", app.Name)
			}
		}
	}
	return pending, err
}

func (s *Store) claimExistingSecret(ctx context.Context, app *appv1alpha1.ApplicationManager, original *corev1.Secret) error {
	secret, err := s.client.CoreV1().Secrets(original.Namespace).Get(ctx, original.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	stored, ok := grantFromSecret(secret)
	if !ok || secret.UID != original.UID || stored.AppName != app.Spec.AppName ||
		!credentialIdentity(stored.AppName, app.Spec.AppOwner, stored.OlaresID) {
		return fmt.Errorf("credential Secret is incomplete or does not match the installed app")
	}
	if stored.SID != "" && len(secret.Annotations[installationIDAnnotation]) != 0 {
		input := credentialRequest{Username: app.Spec.AppOwner, AppName: stored.AppName, InstallationID: secret.Annotations[installationIDAnnotation]}
		active, err := s.cli.list(ctx, app.Spec.AppOwner)
		if err != nil {
			return err
		}
		bound, err := findInstallation(active, input, stored.SID)
		if err != nil {
			return err
		}
		if bound != stored.SID {
			return fmt.Errorf("stored application credential is no longer active")
		}
		if secret.Annotations[clientIDAnnotation] != input.clientID() {
			return s.saveCredential(ctx, secret, input.AppName, bound, input.clientID(), secret.Data[KeyCredentialFile])
		}
		return nil
	}
	secret, err = s.installationSecret(ctx, original.Namespace, stored.AppName)
	if err != nil {
		return err
	}
	input := credentialRequest{Username: app.Spec.AppOwner, AppName: stored.AppName, InstallationID: secret.Annotations[installationIDAnnotation]}
	_, err = s.claim(ctx, secret, input, stored)
	return err
}

func (s *Store) recordClaimStatus(ctx context.Context, pending int, complete bool) error {
	maps := s.client.CoreV1().ConfigMaps(credentialControllerNamespace)
	record := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: ClaimStatusName},
		Data: map[string]string{
			"complete":           strconv.FormatBool(complete && pending == 0),
			"pending":            strconv.Itoa(pending),
			"pod_uid":            os.Getenv("POD_UID"),
			"last_scan_finished": time.Now().UTC().Format(time.RFC3339Nano),
		},
	}
	existing, err := maps.Get(ctx, record.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = maps.Create(ctx, record, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	existing.Data = record.Data
	_, err = maps.Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func (s *Store) reconcileOrphans(ctx context.Context, reader client.Reader, username string) error {
	credentialOperations.Lock()
	defer credentialOperations.Unlock()

	active, err := s.cli.list(ctx, username)
	if err != nil || len(active) == 0 {
		return err
	}
	references, err := s.credentialReferences(ctx, reader, username, active)
	if err != nil {
		return err
	}

	for _, candidate := range active {
		if references[candidate.SID] {
			continue
		}
		current, err := s.cli.list(ctx, username)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(current, func(grant Grant) bool {
			return grant.SID == candidate.SID && grant.ClientID == candidate.ClientID
		}) {
			continue
		}
		// An install or claim in another process may have saved a Secret since the first scan.
		currentReferences, err := s.credentialReferences(ctx, reader, username, current)
		if err != nil {
			return err
		}
		if !currentReferences[candidate.SID] {
			if err := s.cli.revoke(ctx, username, candidate.SID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) credentialReferences(ctx context.Context, reader client.Reader, username string, active []Grant) (map[string]bool, error) {
	installations, err := applicationInstallations(ctx, reader)
	if err != nil {
		return nil, err
	}
	expected := make(map[string]bool)
	for namespace, apps := range installations {
		for _, app := range apps {
			if app.Spec.AppOwner != username {
				continue
			}
			if !app.DeletionTimestamp.IsZero() ||
				(app.Status.State != appv1alpha1.Running && app.Status.State != appv1alpha1.Stopped && !app.Status.Completed) {
				return nil, fmt.Errorf("application operation in progress")
			}
			required, err := expectsCredential(app)
			if err != nil {
				return nil, err
			}
			expected[namespace] = expected[namespace] || required
		}
	}
	references := make(map[string]bool)
	complete := true
	err = s.scanSecrets(ctx, username, func(secret *corev1.Secret) {
		app, err := installationForSecret(installations, secret)
		if err != nil {
			complete = false
			return
		}
		if app.Spec.AppOwner != username {
			return
		}
		delete(expected, secret.Namespace)
		stored, ok := grantFromSecret(secret)
		if !ok || stored.SID == "" || !credentialIdentity(app.Spec.AppName, username, stored.OlaresID) ||
			stored.AppName != app.Spec.AppName || secret.Annotations[installationIDAnnotation] == "" ||
			!secret.DeletionTimestamp.IsZero() {
			complete = false
			return
		}
		input := credentialRequest{Username: username, AppName: stored.AppName, InstallationID: secret.Annotations[installationIDAnnotation]}
		bound, err := findInstallation(active, input, stored.SID)
		if err != nil || bound != stored.SID || references[stored.SID] {
			complete = false
			return
		}
		references[stored.SID] = true
	})
	if err != nil {
		return nil, err
	}
	for _, needsSecret := range expected {
		complete = complete && !needsSecret
	}
	if !complete {
		return nil, fmt.Errorf("application credential reference scan is incomplete")
	}
	return references, nil
}

func expectsCredential(app *appv1alpha1.ApplicationManager) (bool, error) {
	if app.Spec.Config == "" {
		return false, nil
	}
	var config struct{ LoginOlaresCLI bool }
	if err := json.Unmarshal([]byte(app.Spec.Config), &config); err != nil {
		return false, fmt.Errorf("unreadable installed application config")
	}
	return config.LoginOlaresCLI, nil
}

func applicationInstallations(ctx context.Context, reader client.Reader) (map[string][]*appv1alpha1.ApplicationManager, error) {
	var list appv1alpha1.ApplicationManagerList
	if err := reader.List(ctx, &list); err != nil {
		return nil, err
	}
	installations := make(map[string][]*appv1alpha1.ApplicationManager)
	for i := range list.Items {
		app := &list.Items[i]
		if app.Status.State != appv1alpha1.Uninstalled && app.Spec.AppNamespace != "" && app.Spec.AppOwner != "" {
			installations[app.Spec.AppNamespace] = append(installations[app.Spec.AppNamespace], app)
		}
	}
	return installations, nil
}

func installationForSecret(installations map[string][]*appv1alpha1.ApplicationManager, secret *corev1.Secret) (*appv1alpha1.ApplicationManager, error) {
	name := secret.Labels[appLabel]
	if name == "" {
		grant, ok := grantFromSecret(secret)
		if !ok {
			return nil, fmt.Errorf("cannot identify application from credential Secret")
		}
		name = grant.AppName
	}
	var match *appv1alpha1.ApplicationManager
	for _, app := range installations[secret.Namespace] {
		if app.Spec.AppName != name {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("multiple installation records match the credential Secret")
		}
		match = app
	}
	if match == nil || strings.TrimSpace(match.Spec.AppOwner) == "" {
		return nil, fmt.Errorf("credential Secret has no matching application installation")
	}
	return match, nil
}

func (s *Store) scanSecrets(ctx context.Context, owner string, visit func(*corev1.Secret)) error {
	if os.Getenv("TRAFFIC_INSTALLATION_UID") != "" {
		return s.scanReleaseSecrets(ctx, owner, visit)
	}
	options := metav1.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.name", CredentialSecretName).String(), Limit: 100}
	for {
		page, err := s.client.CoreV1().Secrets(metav1.NamespaceAll).List(ctx, options)
		if err != nil {
			return err
		}
		for i := range page.Items {
			if page.Items[i].Name == CredentialSecretName {
				visit(&page.Items[i])
			}
		}
		if page.Continue == "" {
			return nil
		}
		options.Continue = page.Continue
	}
}

// The mesh runtime can only read Secrets inside locally bound releases.
// Discover application namespaces independently of ApplicationManagers so
// an orphaned Secret still prevents premature revocation.
func (s *Store) scanReleaseSecrets(ctx context.Context, owner string, visit func(*corev1.Secret)) error {
	selector := constants.ApplicationNameLabel + "," + constants.ApplicationInstallUserLabel
	if owner != "" {
		selector += "=" + owner
	}
	options := metav1.ListOptions{LabelSelector: selector, Limit: 100}
	for {
		page, err := s.client.CoreV1().Namespaces().List(ctx, options)
		if err != nil {
			return err
		}
		for i := range page.Items {
			ns := &page.Items[i]
			if !mesh.ReleaseNamespace(ns.Name) {
				continue
			}
			if ns.DeletionTimestamp != nil || ns.Labels[constants.ApplicationInstallUserLabel] == "" || ns.Labels[constants.ApplicationNameLabel] == "" {
				return errors.New("incomplete application namespace inventory")
			}
			secret, err := s.client.CoreV1().Secrets(ns.Name).Get(ctx, CredentialSecretName, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			visit(secret)
		}
		if page.Continue == "" {
			return nil
		}
		options.Continue = page.Continue
	}
}
