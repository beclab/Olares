// Package systemaccess installs reviewed system grants with the installer's
// credentials. Neither the application nor the executor can publish these specs.
package systemaccess

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DesktopOperations is the reviewed catalog for the desktop application.
// The receiver also checks the caller's permissions for each operation.
//
//go:embed desktop_operations.yaml
var DesktopOperations string

// DesktopRead authorizes the bootstrap environment read.
// Only the controller may populate publication and observed identity fields.
const DesktopRead = `apiVersion: access.olares.io/v1alpha2
kind: AppCapabilitySet
metadata:
  name: app-service-api-v1
  namespace: os-app-access
spec:
  target:
    namespace: os-framework
    service: app-service
    portName: api
    serviceAccount: app-service-runtime
  capabilities:
    - name: read-system-envs
      method: GET
      path: /app-service/v1/systemenvs
      pathType: Exact
      allowedSources:
        - type: SystemApp
          application: olares-app
          serviceAccount: system-frontend
---
apiVersion: access.olares.io/v1alpha2
kind: AppAccessPolicy
metadata:
  name: desktop-read-system-envs
  namespace: os-app-access
spec:
  system:
    source:
      namespaceType: UserSpace
      application: olares-app
      serviceAccount: system-frontend
    targetRef: app-service-api-v1
    capabilities: [read-system-envs]
  desiredState: Active
`

// LauncherRead derives the tenant from the authenticated BFL identity.
const LauncherRead = `apiVersion: access.olares.io/v1alpha2
kind: AppCapabilitySet
metadata:
  name: bfl-app-list-v1
  namespace: os-app-access
spec:
  target:
    namespace: os-framework
    service: app-service
    portName: api
    serviceAccount: app-service-runtime
  capabilities:
    - name: list-own-apps
      method: GET
      path: /app-service/v1/tenant/apps
      pathType: Exact
      allowedSources:
        - type: SystemApp
          application: bfl
          serviceAccount: bytetrade-controller
---
apiVersion: access.olares.io/v1alpha2
kind: AppAccessPolicy
metadata:
  name: bfl-list-own-apps
  namespace: os-app-access
spec:
  system:
    source:
      namespaceType: UserSpace
      application: bfl
      serviceAccount: bytetrade-controller
    targetRef: bfl-app-list-v1
    capabilities: [list-own-apps]
  desiredState: Active
`

const group = "access.olares.io"

// Bundled distinguishes an older wizard from an incomplete access release.
func Bundled(dir string) (bool, error) {
	root := filepath.Join(dir, "wizard/config")
	// The settings chart exists even in releases predating access control.
	// A missing installer directory must not look like a legacy release.
	if info, err := os.Stat(filepath.Join(root, "settings/Chart.yaml")); err != nil {
		return false, err
	} else if !info.Mode().IsRegular() || info.Size() == 0 {
		return false, fmt.Errorf("invalid settings chart")
	}
	files := []string{
		"os-framework/templates/deploy/traffic-controller.yaml",
		"settings/templates/crds/appcapabilitysets.access.olares.io.yaml",
		"settings/templates/crds/appaccessrequests.access.olares.io.yaml",
		"settings/templates/crds/appaccesspolicies.access.olares.io.yaml",
	}
	var found int
	for _, file := range files {
		info, err := os.Stat(filepath.Join(root, file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return false, fmt.Errorf("invalid access template %s", file)
		}
		found++
	}
	if found != 0 && found != len(files) {
		return false, fmt.Errorf("incomplete access release")
	}
	return found != 0, nil
}

type installation struct {
	completedWizard                 bool
	caller                          string
	namespaceUID, setUID, policyUID types.UID
	frameworkUID, callerUID         types.UID
	set, policy                     unstructured.Unstructured
}

// Install waits for the initial user's verified identity and the remaining
// system application paths. The controller discovers later users.
func Install(ctx context.Context, c client.Client, user string) error {
	return InstallUser(ctx, c, user, false)
}

// InstallUser also handles upgrades. A completed user's wizard may have been uninstalled. Still publish the
// global grant for the next tenant without requiring an absent caller.
func InstallUser(ctx context.Context, c client.Client, user string, completedWizard bool) error {
	return installUserGrants(ctx, c, user, 2*time.Second, completedWizard, DesktopRead, LauncherRead, DesktopOperations, DesktopVault, WizardVault)
}

func installUserGrants(ctx context.Context, c client.Client, user string, interval time.Duration, completedWizard bool, grants ...string) error {
	if len(grants) == 0 {
		return fmt.Errorf("empty platform release")
	}
	installs := make([]installation, len(grants))
	if len(validation.IsDNS1123Label(user)) != 0 || len(validation.IsDNS1123Label("user-system-"+user)) != 0 {
		return fmt.Errorf("invalid desktop owner")
	}
	for index, raw := range grants {
		i := &installs[index]
		i.caller = "user-space-" + user
		i.completedWizard = completedWizard && raw == WizardVault
		dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096)
		for _, obj := range []*unstructured.Unstructured{&i.set, &i.policy} {
			if err := dec.Decode(obj); err != nil {
				return fmt.Errorf("decode platform grant: %w", err)
			}
		}
	}
	var pending string
	err := wait.PollUntilContextCancel(ctx, interval, true, func(ctx context.Context) (bool, error) {
		var err error
		pending = ""
		for j := range installs {
			var waiting string
			waiting, err = installs[j].step(ctx, c)
			if err != nil {
				pending = waiting
				break
			}
			if pending == "" {
				pending = waiting
			}
		}
		if err == nil && pending == "" {
			// Keep the same UID pins and recheck revocation on every retry.
			pending, err = checkBuiltins(ctx, c, user)
			if apierrors.IsNotFound(err) {
				return false, nil
			}
		}
		if apierrors.IsAlreadyExists(err) || apierrors.IsConflict(err) || apierrors.IsServiceUnavailable(err) || apierrors.IsTooManyRequests(err) || apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) {
			pending = "Kubernetes API retry"
			return false, nil
		}
		return pending == "", err
	})
	if err != nil {
		return fmt.Errorf("install platform access (%s): %w", pending, err)
	}
	return nil
}

// An existing inventory must agree before the installer fills in either
// object. Never apply over a revoked grant, adopt a new UID or write status.
func (i *installation) step(ctx context.Context, c client.Client) (string, error) {
	var ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: i.set.GetNamespace()}, &ns); err != nil {
		return "access namespace", err
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Labels[group+"/managed"] != "true" || i.namespaceUID != "" && i.namespaceUID != ns.UID {
		return "access namespace", fmt.Errorf("unmanaged or replaced namespace")
	}
	i.namespaceUID = ns.UID
	var guard admission.ValidatingWebhookConfiguration
	if err := c.Get(ctx, client.ObjectKey{Name: "access-guard"}, &guard); err != nil {
		return "access admission registration", client.IgnoreNotFound(err)
	}
	if guard.Annotations[group+"/installation"] != string(ns.UID) || !protectsGrants(&guard) {
		return "access admission registration", fmt.Errorf("missing protection or foreign installation")
	}
	raw := ns.Annotations[group+"/namespaces"]
	var spaces map[string]string
	if raw == "" || guard.Annotations[group+"/scope"] != fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) {
		return "access scope registration", nil
	}
	if err := json.Unmarshal([]byte(raw), &spaces); err != nil {
		return "access scope", err
	}
	if spaces["os-framework"] == "" || spaces[i.caller] == "" {
		return "framework and desktop enrollment", nil
	}
	for name, pin := range map[string]*types.UID{"os-framework": &i.frameworkUID, i.caller: &i.callerUID} {
		id, mesh, _ := strings.Cut(spaces[name], "/")
		var live core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &live); err != nil {
			return name, err
		}
		if id == "" || live.UID != types.UID(id) || (*pin != "" && live.UID != *pin) ||
			live.DeletionTimestamp != nil || live.Status.Phase != core.NamespaceActive ||
			(mesh != "true" && (name == "os-framework" || mesh != "false")) {
			return name, fmt.Errorf("unavailable or replaced access scope")
		}
		*pin = live.UID
	}

	policy, err := read(ctx, c, &i.policy, &i.policyUID)
	if err != nil {
		return i.policy.GetName(), err
	}
	set, err := read(ctx, c, &i.set, &i.setUID)
	if err != nil {
		return i.set.GetName(), err
	}
	if set == nil {
		if policy != nil {
			return i.set.GetName(), fmt.Errorf("existing grant lost its capability set")
		}
		return i.set.GetName(), create(ctx, c, &i.set, &i.setUID)
	}
	if policy == nil {
		return i.policy.GetName(), create(ctx, c, &i.policy, &i.policyUID)
	}
	if !i.applied(set, policy, time.Now()) {
		return "controller publication and desktop identity", nil
	}
	return "", nil
}

func read(ctx context.Context, c client.Client, want *unstructured.Unstructured, pin *types.UID) (*unstructured.Unstructured, error) {
	live := &unstructured.Unstructured{}
	live.SetGroupVersionKind(want.GroupVersionKind())
	if err := c.Get(ctx, client.ObjectKeyFromObject(want), live); err != nil {
		if *pin == "" && apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if err := check(live, want, pin); err != nil {
		return nil, err
	}
	return live, nil
}

func create(ctx context.Context, c client.Client, want *unstructured.Unstructured, pin *types.UID) error {
	live := want.DeepCopy()
	if err := c.Create(ctx, live, &client.CreateOptions{FieldValidation: metav1.FieldValidationStrict}); err != nil {
		return err
	}
	return check(live, want, pin)
}

func check(live, want *unstructured.Unstructured, pin *types.UID) error {
	if live.GetUID() == "" || (*pin != "" && *pin != live.GetUID()) || live.GetDeletionTimestamp() != nil || len(live.GetOwnerReferences()) != 0 || len(live.GetFinalizers()) != 0 ||
		client.ObjectKeyFromObject(live) != client.ObjectKeyFromObject(want) || live.GroupVersionKind() != want.GroupVersionKind() {
		return fmt.Errorf("unexpected grant identity")
	}
	if field(live, "spec", "desiredState") == "Revoked" {
		return fmt.Errorf("system grant was permanently revoked")
	}
	if !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
		return fmt.Errorf("conflicting system grant spec")
	}
	*pin = live.GetUID()
	return nil
}

func field(obj *unstructured.Unstructured, path ...string) string {
	v, _, _ := unstructured.NestedString(obj.Object, path...)
	return v
}

func (i *installation) applied(set, policy *unstructured.Unstructured, now time.Time) bool {
	for _, k := range []string{"serviceUID", "accountUID", "workloadUID"} {
		if field(set, "status", "publication", "receiver", k) == "" {
			return false
		}
	}
	selector, _, _ := unstructured.NestedStringMap(set.Object, "status", "publication", "receiver", "selector")
	port, _, _ := unstructured.NestedInt64(set.Object, "status", "publication", "receiver", "port")
	target, _, _ := unstructured.NestedInt64(set.Object, "status", "publication", "receiver", "targetPort")
	gen, _, _ := unstructured.NestedInt64(policy.Object, "status", "observedGeneration")
	ids, _, _ := unstructured.NestedStringMap(policy.Object, "status", "identities")
	count, found, err := unstructured.NestedInt64(policy.Object, "status", "matchedInstances")
	if !found || err != nil || count != int64(len(ids)) {
		return false
	}
	until, err := time.Parse(time.RFC3339, field(policy, "status", "validUntil"))
	expected := int64(6755)
	if field(set, "spec", "target", "service") == "vault-server" {
		expected = 3000
	}
	applied := err == nil && now.Before(until) && field(policy, "status", "phase") == "Applied" && (ids[i.caller] != "" || i.completedWizard && count > 0)
	if i.completedWizard && count == 0 && field(policy, "status", "phase") == "Blocked" && field(policy, "status", "reason") == "NoVerifiedBinding" {
		applied = true
	}
	return applied && len(selector) != 0 && port == expected && target == expected && field(set, "status", "publication", "receiver", "namespaceUID") == string(i.frameworkUID) &&
		gen > 0 && gen == policy.GetGeneration() &&
		field(set, "status", "publication", "uid") == string(i.setUID) &&
		field(policy, "status", "publication", "uid") == string(i.policyUID) &&
		field(policy, "status", "publication", "targetUID") == string(i.setUID)
}

// The guard refuses to enroll objects created before its registration.
// Check fail-closed protection for the specs and their status writers.
func protectsGrants(g *admission.ValidatingWebhookConfiguration) bool {
	if g.DeletionTimestamp != nil {
		return false
	}
	for _, w := range g.Webhooks {
		svc := w.ClientConfig.Service
		if w.Name != "objects."+group || w.FailurePolicy == nil || *w.FailurePolicy != admission.Fail || svc == nil || svc.Namespace != "os-framework" || svc.Name != "app-admission" ||
			svc.Path == nil || *svc.Path != "/app-service/v1/access/validate" || svc.Port == nil || *svc.Port != 8433 ||
			len(w.ClientConfig.CABundle) == 0 || len(w.MatchConditions) != 0 || !empty(w.NamespaceSelector) || !empty(w.ObjectSelector) {
			continue
		}
		for _, rule := range w.Rules {
			if slices.Contains(rule.Operations, admission.Create) && slices.Contains(rule.Operations, admission.Update) && slices.Contains(rule.Operations, admission.Delete) &&
				slices.Contains(rule.APIGroups, group) && slices.Contains(rule.APIVersions, "v1alpha2") &&
				rule.Scope != nil && *rule.Scope == admission.NamespacedScope &&
				slices.Contains(rule.Resources, "appcapabilitysets") && slices.Contains(rule.Resources, "appcapabilitysets/status") &&
				slices.Contains(rule.Resources, "appaccesspolicies") && slices.Contains(rule.Resources, "appaccesspolicies/status") {
				return true
			}
		}
	}
	return false
}

func empty(s *metav1.LabelSelector) bool {
	return s == nil || len(s.MatchLabels)+len(s.MatchExpressions) == 0
}

// UserCharts also handles an installer directory reused across releases.
// Copying the current wizard does not remove obsolete chart directories.
func UserCharts(dir string, bundled bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list system charts: %w", err)
	}
	var charts []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || (bundled && entry.Name() == "systemserver") {
			continue
		}
		charts = append(charts, entry.Name())
	}
	return charts, nil
}
