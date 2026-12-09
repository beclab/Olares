package utils

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// The marker ships with the chart, so a newer CLI can still install an older bundle.
func ControllerFrameworkChart(dir string) (bool, error) {
	_, err := os.Stat(filepath.Join(dir, "templates", "deploy", "appservice_api_guard.yaml"))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func releaseHasTemplate(rev *release.Release, name string) bool {
	if rev == nil || rev.Chart == nil {
		return false
	}
	for _, f := range rev.Chart.Templates {
		if filepath.Base(f.Name) == name {
			return true
		}
	}
	return false
}

func readInventory(ctx context.Context, kube kubernetes.Interface, namespace, record string) (*core.ConfigMap, error) {
	cm, err := kube.CoreV1().ConfigMaps(namespace).Get(ctx, record, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if cm.DeletionTimestamp != nil || len(cm.OwnerReferences) != 0 || cm.Labels[catalog.OwnerLabel] != catalog.Owner || cm.Annotations["meta.helm.sh/release-name"] != "" {
		return nil, fmt.Errorf("unexpected owner of policy inventory %s/%s", namespace, record)
	}
	return cm, nil
}

func saveInventory(ctx context.Context, kube kubernetes.Interface, namespace, record string, current *core.ConfigMap, data map[string]string) error {
	api := kube.CoreV1().ConfigMaps(namespace)
	if current == nil {
		_, err := api.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: record, Namespace: namespace, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Data: data}, meta.CreateOptions{})
		return err
	}
	if maps.Equal(data, current.Data) {
		return nil
	}
	updated := current.DeepCopy()
	updated.Data = data
	_, err := api.Update(ctx, updated, meta.UpdateOptions{})
	return err
}

func encodeInventory(f fm.Framework) (map[string]string, error) {
	if _, err := f.Objects(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(f)
	return map[string]string{"phase": f.Phase, "inventory": string(b)}, err
}

func readFramework(cm *core.ConfigMap) (fm.Framework, error) {
	var f fm.Framework
	if cm == nil {
		return f, fmt.Errorf("framework policy inventory is missing")
	}
	if err := json.Unmarshal([]byte(cm.Data["inventory"]), &f); err != nil {
		return f, err
	}
	if f.Phase != cm.Data["phase"] {
		return f, fmt.Errorf("inconsistent framework policy rollout phase")
	}
	return f, f.Validate()
}

func migrateFramework(previous map[string]any, tenants []AppServiceAPITenant) (fm.Framework, error) {
	values := map[string]any{}
	if err := prepareAppServiceAPIValues(values, previous, tenants); err != nil {
		return fm.Framework{}, err
	}
	f, err := fm.ImportFramework(values["appServiceAPI"], values["marketBackendMTLS"])
	if err != nil {
		return f, err
	}
	if src, ok := previous["filesBackendHTTPMesh"]; ok {
		raw, err := json.Marshal(src)
		if err != nil {
			return f, err
		}
		if err := json.Unmarshal(raw, &f.Files); err != nil {
			return f, err
		}
	}
	if raw, ok := previous["vaultRPCPostOnly"]; ok {
		var good bool
		f.VaultPostOnly, good = raw.(bool)
		if !good {
			return f, fmt.Errorf("invalid legacy Vault RPC policy")
		}
	}
	return f, f.Validate()
}

func refreshFramework(f fm.Framework, users []AppServiceAPITenant) (fm.Framework, error) {
	old := map[string]fm.Tenant{}
	for _, t := range f.Tenants {
		old[t.Name] = t
	}
	f.Tenants = nil
	present := make(map[string]bool, len(users))
	owners := 0
	for _, u := range users {
		present[u.Name] = true
		t := old[u.Name]
		if u.UID != "" && t.UserUID != "" && t.UserUID != u.UID {
			t = fm.Tenant{}
			f.VaultClients = slices.DeleteFunc(f.VaultClients, func(n string) bool { return n == u.Name })
		}
		if u.UID != "" {
			t.UserUID = u.UID
		}
		t.Name = u.Name
		t.Provisioner = u.Role == "owner" || t.Provisioner && u.Role == "admin"
		if u.Role == "owner" {
			owners++
		}
		f.Tenants = append(f.Tenants, t)
	}
	f.VaultClients = slices.DeleteFunc(f.VaultClients, func(name string) bool { return !present[name] })
	if owners != 1 {
		return f, fmt.Errorf("framework enrollment requires one owner")
	}
	slices.SortFunc(f.Tenants, func(a, b fm.Tenant) int { return strings.Compare(a.Name, b.Name) })
	return f, f.Validate()
}

func existingVaultClients(rev *release.Release) ([]string, error) {
	if rev == nil {
		return nil, nil
	}
	var names []string
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(rev.Manifest), 4096)
	for {
		var o unstructured.Unstructured
		err := decoder.Decode(&o)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if t, ok := strings.CutPrefix(o.GetName(), "vault-rpc-existing-"); ok && o.GetKind() == "AuthorizationPolicy" && o.GetNamespace() == frameworkRelease && o.GetAPIVersion() == "policy.linkerd.io/v1alpha1" {
			names = append(names, t)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func PrepareFrameworkPolicies(ctx context.Context, config *rest.Config, cfg *action.Configuration, dir string, values map[string]any, tenants []AppServiceAPITenant) error {
	current, err := ControllerFrameworkChart(dir)
	if err != nil {
		return err
	}
	if !current {
		return PrepareAppServiceAPIValues(cfg, frameworkRelease, values, tenants)
	}
	return PrepareFrameworkController(ctx, config, cfg, tenants)
}

func PrepareFrameworkController(ctx context.Context, config *rest.Config, cfg *action.Configuration, users []AppServiceAPITenant) error {
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	prev, err := cfg.Releases.Deployed(frameworkRelease)
	if err != nil && !errors.Is(err, driver.ErrNoDeployedReleases) && !errors.Is(err, driver.ErrReleaseNotFound) {
		return err
	}
	cm, err := readInventory(ctx, kube, frameworkRelease, fm.FrameworkRecord)
	if err != nil {
		return err
	}
	var state fm.Framework
	if cm != nil {
		state, err = readFramework(cm)
		if err == nil && (len(users) != 1 || users[0].UID != "") {
			// Only the upgrade inventory enumerates existing accounts. A cold
			// installer resuming with its single owner cannot revoke other tenants.
			state, err = refreshFramework(state, users)
		}
	} else {
		if releaseHasTemplate(prev, "appservice_api_guard.yaml") {
			return fmt.Errorf("existing framework lost its enrolled policy inventory")
		}
		var values map[string]any
		if prev != nil {
			values = prev.Config
		}
		state, err = migrateFramework(values, users)
		state.DirectAuth = prev == nil
		if state.DirectAuth {
			state.VaultPostOnly = true
		}
		if err == nil {
			state.VaultClients, err = existingVaultClients(prev)
		}
		if err == nil {
			state, err = refreshFramework(state, users)
		}
	}
	if err != nil {
		return err
	}
	// Backfill a proxy already present on older installations only when no
	// launcher owns its normal Vault grant.
	if !state.DirectAuth {
		for _, t := range state.Tenants {
			proxy, e := kube.AppsV1().Deployments("user-system-"+t.Name).Get(ctx, "system-server", meta.GetOptions{})
			if e != nil && !apierrors.IsNotFound(e) {
				return e
			}
			if e != nil || proxy.DeletionTimestamp != nil || proxy.Spec.Template.Spec.ServiceAccountName != "bytetrade-sys-ops" {
				continue
			}
			gvr, _ := fm.Resource("AuthorizationPolicy")
			_, e = dc.Resource(gvr).Namespace(frameworkRelease).Get(ctx, "vault-rpc-"+t.Name, meta.GetOptions{})
			if e != nil && !apierrors.IsNotFound(e) {
				return e
			}
			if apierrors.IsNotFound(e) {
				state.VaultClients = append(state.VaultClients, t.Name)
			}
		}
	}
	slices.Sort(state.VaultClients)
	state.VaultClients = slices.Compact(state.VaultClients)
	data, err := encodeInventory(state)
	if err != nil {
		return err
	}
	if err := ensurePolicyRole(ctx, kube, frameworkRelease); err != nil {
		return err
	}
	if err := saveInventory(ctx, kube, frameworkRelease, fm.FrameworkRecord, cm, data); err != nil {
		return err
	}
	if prev != nil {
		objects, err := state.Objects()
		if err != nil {
			return err
		}
		return waitForReleaseHandoff(ctx, dc, prev, frameworkRelease, fm.FrameworkRecord, objects)
	}
	return nil
}

func ensurePolicyRole(ctx context.Context, kube kubernetes.Interface, ns string) error {
	roleName := "olares-release-policy"
	metadata := meta.ObjectMeta{Namespace: ns, Name: roleName, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}
	rules := []rbac.PolicyRule{
		{APIGroups: []string{"policy.linkerd.io"}, Resources: []string{"servers", "authorizationpolicies", "meshtlsauthentications"}, Verbs: []string{"get", "list", "create", "update", "delete"}},
		{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get", "list", "create", "update", "delete"}},
	}
	if ns == fm.Namespace {
		// Bind the initially unknown owner UID exactly once after IAM starts.
		rules = append(rules, rbac.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, ResourceNames: []string{fm.FrameworkRecord}, Verbs: []string{"update"}})
	}
	return ensureEnrollmentRole(ctx, kube, metadata, rules)
}

func ensureEnrollmentRole(ctx context.Context, kube kubernetes.Interface, metadata meta.ObjectMeta, rules []rbac.PolicyRule) error {
	ns, roleName := metadata.Namespace, metadata.Name
	roles := kube.RbacV1().Roles(ns)
	role, err := roles.Get(ctx, roleName, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = roles.Create(ctx, &rbac.Role{ObjectMeta: metadata, Rules: rules}, meta.CreateOptions{})
	} else if err == nil && (role.Labels[catalog.OwnerLabel] != catalog.Owner || role.DeletionTimestamp != nil || !reflect.DeepEqual(role.Rules, rules)) {
		return fmt.Errorf("unexpected mesh Role in %s", ns)
	}
	if err != nil {
		return err
	}
	bindings := kube.RbacV1().RoleBindings(ns)
	binding := &rbac.RoleBinding{ObjectMeta: metadata, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: roleName}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: catalog.Owner, Namespace: "kube-system"}}}
	live, err := bindings.Get(ctx, roleName, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = bindings.Create(ctx, binding, meta.CreateOptions{})
	} else if err == nil && (live.Labels[catalog.OwnerLabel] != catalog.Owner || live.DeletionTimestamp != nil || live.RoleRef != binding.RoleRef || !reflect.DeepEqual(live.Subjects, binding.Subjects)) {
		return fmt.Errorf("unexpected mesh RoleBinding in %s", ns)
	}
	return err
}

// A pre-mesh release can exist before the Linkerd APIs are installed. Gate
// the Helm upgrade only on policies removed from the deployed manifest that
// the controller will continue to enforce. New listeners have a separate
// readiness gate before their workloads switch to strict mode.
func waitForReleaseHandoff(ctx context.Context, dc dynamic.Interface, previous *release.Release, ns, record string, desired []unstructured.Unstructured) error {
	if previous == nil {
		return nil
	}
	type key struct{ version, kind, name string }
	wanted := make(map[key]unstructured.Unstructured, len(desired))
	for _, policy := range desired {
		wanted[key{policy.GetAPIVersion(), policy.GetKind(), policy.GetName()}] = policy
	}
	var tracked []unstructured.Unstructured
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(previous.Manifest), 4096)
	for {
		var o unstructured.Unstructured
		err := decoder.Decode(&o)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read deployed %s manifest: %w", ns, err)
		}
		if o.GetNamespace() != "" && o.GetNamespace() != ns {
			continue
		}
		if policy, ok := wanted[key{o.GetAPIVersion(), o.GetKind(), o.GetName()}]; ok {
			tracked = append(tracked, policy)
		}
	}
	return waitControllerObjects(ctx, dc, ns, record, tracked)
}

func waitControllerObjects(ctx context.Context, dc dynamic.Interface, ns, record string, objects []unstructured.Unstructured) error {
	byKind := make(map[string][]unstructured.Unstructured)
	for _, policy := range objects {
		byKind[policy.GetKind()] = append(byKind[policy.GetKind()], policy)
	}
	if len(byKind) == 0 {
		return nil
	}
	pending := ""
	err := wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		for kind, policies := range byKind {
			gvr, _ := fm.Resource(kind)
			list, err := dc.Resource(gvr).Namespace(ns).List(ctx, meta.ListOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			byName := map[string]*unstructured.Unstructured{}
			for i := range list.Items {
				o := &list.Items[i]
				byName[o.GetName()] = o
			}
			for _, want := range policies {
				pending = kind + "/" + want.GetName()
				live := byName[want.GetName()]
				if live == nil || live.GetDeletionTimestamp() != nil || live.GetLabels()[catalog.OwnerLabel] != catalog.Owner ||
					live.GetLabels()[fm.MigratedLabel] != record || live.GetAnnotations()["helm.sh/resource-policy"] != "keep" || !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
					return false, nil
				}
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("wait for controller policy %s in %s: %w", pending, ns, err)
	}
	return nil
}

func policyManifest(objects []unstructured.Unstructured) (string, error) {
	var out bytes.Buffer
	for i := range objects {
		out.WriteString("---\n")
		if err := json.NewEncoder(&out).Encode(objects[i].Object); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

func manifestWorkloadEnrolled(manifest, kind, name, label string) bool {
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 4096)
	for {
		var o unstructured.Unstructured
		if err := decoder.Decode(&o); err != nil {
			return false
		}
		if o.GetKind() != kind || o.GetName() != name {
			continue
		}
		labels, _, _ := unstructured.NestedStringMap(o.Object, "spec", "template", "metadata", "labels")
		return labels[label] == "required"
	}
}
