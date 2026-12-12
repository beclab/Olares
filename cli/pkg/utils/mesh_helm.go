package utils

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

type meshResourceKey struct {
	group, kind, namespace, name string
	mesh                         bool
}

type meshOwnershipRenderer struct {
	release, namespace string
	namespaceFor       func(schema.GroupVersionKind) (bool, error)
	lookup             func(schema.GroupVersionKind, meshResourceKey) (*unstructured.Unstructured, error)
	previous           map[meshResourceKey]schema.GroupVersionKind
	strictAuthPlanned  bool
	policyReview       func(observation.Review) (string, error)
}

// The renderer is deliberately scoped to platform and tenant mesh releases.
// Other Helm callers retain the default ownership checks.
func newMeshOwnershipRenderer(ctx context.Context, cfg *action.Configuration, name, namespace string) (postrender.PostRenderer, error) {
	if !meshRelease(name, namespace) {
		return nil, nil
	}
	if cfg.RESTClientGetter == nil {
		return nil, fmt.Errorf("mesh Helm release requires Kubernetes discovery")
	}
	config, err := cfg.RESTClientGetter.ToRESTConfig()
	if err != nil {
		return nil, err
	}
	mapper, err := cfg.RESTClientGetter.ToRESTMapper()
	if err != nil {
		return nil, err
	}
	api, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, err
	}
	r := &meshOwnershipRenderer{policyReview: func(q observation.Review) (string, error) { return observation.Decide(ctx, kube, q) }, release: name, namespace: namespace, previous: map[meshResourceKey]schema.GroupVersionKind{}}
	mappings := make(map[schema.GroupVersionKind]*meta.RESTMapping)
	find := func(gvk schema.GroupVersionKind) (*meta.RESTMapping, error) {
		if mapping := mappings[gvk]; mapping != nil {
			return mapping, nil
		}
		mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err == nil {
			mappings[gvk] = mapping
		}
		return mapping, err
	}
	r.namespaceFor = func(gvk schema.GroupVersionKind) (bool, error) {
		mapping, err := find(gvk)
		if err != nil {
			return false, err
		}
		return mapping.Scope.Name() == meta.RESTScopeNameNamespace, nil
	}
	r.lookup = func(gvk schema.GroupVersionKind, key meshResourceKey) (*unstructured.Unstructured, error) {
		mapping, err := find(gvk)
		if err != nil {
			return nil, err
		}
		return api.Resource(mapping.Resource).Namespace(key.namespace).Get(ctx, key.name, metav1.GetOptions{})
	}
	// Dropping an object that Helm tracked in its last deployed manifest can
	// cause Helm to delete it, even after its live ownership changed.
	rel, err := cfg.Releases.Deployed(name)
	if errors.Is(err, driver.ErrNoDeployedReleases) || errors.Is(err, driver.ErrReleaseNotFound) {
		rel, err = cfg.Releases.Last(name)
	}
	if err != nil && !errors.Is(err, driver.ErrNoDeployedReleases) && !errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, fmt.Errorf("read Helm ownership baseline for %s: %w", name, err)
	}
	if rel != nil {
		if _, err := r.render(bytes.NewBufferString(rel.Manifest), true); err != nil {
			return nil, fmt.Errorf("read previous mesh release manifest: %w", err)
		}
	}
	return r, nil
}

func meshRelease(name, namespace string) bool {
	if namespace == "os-framework" {
		return name == "os-framework"
	}
	tenant, ok := strings.CutPrefix(namespace, "user-space-")
	if !ok || tenant == "" {
		return false
	}
	switch name {
	case "auth", "systemserver", "auth-" + tenant, "launcher-" + tenant, "systemserver-" + tenant:
		return true
	}
	return false
}

func (r *meshOwnershipRenderer) Run(in *bytes.Buffer) (*bytes.Buffer, error) {
	// The strict Auth chart emits both the Server and an enrolled pod template.
	// Treat either marker as a request to require the current admission guard.
	r.strictAuthPlanned = bytes.Contains(in.Bytes(), []byte("name: auth-backend-http\n")) ||
		bytes.Contains(in.Bytes(), []byte("traffic.olares.io/auth-backend-http: strict"))
	return r.render(in, false)
}

func (r *meshOwnershipRenderer) checkRemovedOwnership(rendered map[meshResourceKey]bool) error {
	for key, gvk := range r.previous {
		if rendered[key] {
			continue
		}
		if key.mesh {
			if r.policyReview == nil {
				return fmt.Errorf("missing traffic policy reviewer")
			}
			decision, err := r.policyReview(r.handoff(key))
			if err != nil {
				return err
			}
			if decision != "handoff" && decision != "missing" {
				return fmt.Errorf("previous Helm policy %s/%s awaits controller adoption", key.namespace, key.name)
			}
			continue
		}
		current, err := r.lookup(gvk, key)
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect previous mesh resource %s %s/%s: %w", key.kind, key.namespace, key.name, err)
		}
		if !r.owns(current) {
			return fmt.Errorf("release ownership changed for %s %s/%s", key.kind, key.namespace, key.name)
		}
	}
	return nil
}

func (r *meshOwnershipRenderer) render(in *bytes.Buffer, baseline bool) (*bytes.Buffer, error) {
	reader := yaml.NewYAMLReader(bufio.NewReader(in))
	out := &bytes.Buffer{}
	rendered := map[meshResourceKey]bool{}
	for {
		doc, err := reader.Read()
		if err == io.EOF {
			if !baseline {
				return out, r.checkRemovedOwnership(rendered)
			}
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		var object unstructured.Unstructured
		if err := yaml.Unmarshal(doc, &object); err != nil {
			return nil, fmt.Errorf("decode mesh release resource: %w", err)
		}
		gvk := object.GroupVersionKind()
		key := meshResourceKey{group: gvk.Group, kind: gvk.Kind, namespace: object.GetNamespace(), name: object.GetName(), mesh: isMeshPolicy(&object)}
		if !baseline && ((gvk.Group == "networking.k8s.io" && key.kind == "NetworkPolicy") || key.mesh && !r.managedMeshResource(key)) {
			return nil, fmt.Errorf("chart declares a traffic policy outside the controller inventory: %s/%s", key.kind, key.name)
		}
		preserve := false
		if r.managedMeshResource(key) {
			namespaced, err := r.namespaceFor(gvk)
			if err == nil {
				if key.namespace == "" && namespaced {
					key.namespace = r.namespace
				}
				if baseline {
					r.previous[key] = gvk
				} else {
					preserve, err = r.preserveExternal(gvk, key, &object)
					rendered[key] = true
				}
			}
			if err != nil && key.mesh && !baseline {
				return nil, fmt.Errorf("resolve managed mesh policy %s: %w", key.name, err)
			}
			if err != nil && !meta.IsNoMatchError(err) {
				return nil, fmt.Errorf("check mesh resource %s %s/%s: %w", key.kind, key.namespace, key.name, err)
			}
		}
		if !baseline && !preserve {
			if key.kind == "ValidatingWebhookConfiguration" && key.name == "olares-app-access-catalog" {
				doc, err = json.Marshal(object.Object)
				if err != nil {
					return nil, fmt.Errorf("encode Catalog webhook: %w", err)
				}
			}
			out.WriteString("---\n")
			out.Write(doc)
			out.WriteByte('\n')
		}
	}
}

func (r *meshOwnershipRenderer) preserveExternal(gvk schema.GroupVersionKind, key meshResourceKey, desired *unstructured.Unstructured) (bool, error) {
	if key.mesh {
		if r.policyReview == nil {
			return false, fmt.Errorf("missing traffic policy reviewer")
		}
		q := r.handoff(key)
		q.Objects = []unstructured.Unstructured{*desired}
		decision, err := r.policyReview(q)
		if err != nil {
			return false, err
		}
		if decision != "handoff" {
			return false, fmt.Errorf("Helm policy %s/%s requires controller enrollment", key.namespace, key.name)
		}
		return true, nil
	}
	current, err := r.lookup(gvk, key)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if key.kind == "ValidatingWebhookConfiguration" && key.name == "olares-app-access-catalog" {
		retainLegacyCatalogEndpoint(desired, current)
	}
	if r.owns(current) {
		return false, nil
	}
	if _, wasOwned := r.previous[key]; wasOwned || current.GetDeletionTimestamp() != nil {
		return false, fmt.Errorf("release ownership changed or the resource is terminating")
	}
	manager := current.GetLabels()["app.kubernetes.io/managed-by"]
	if key.kind == "Namespace" && (manager == "" || manager == "app-gateway") {
		for label, value := range desired.GetLabels() {
			if label != "app.kubernetes.io/managed-by" && current.GetLabels()[label] != value {
				return false, fmt.Errorf("externally managed namespace has a different %s label", label)
			}
		}
		return true, nil
	}
	if manager != "" && manager != "app-gateway" && manager != "app-service" {
		return false, fmt.Errorf("resource is managed by %q", manager)
	}
	for _, field := range []string{"spec", "rules", "roleRef", "subjects", "data", "webhooks"} {
		if !meshOwnershipContractMatches(key, field, desired.Object[field], current.Object[field], r.strictAuthPlanned) {
			return false, fmt.Errorf("externally managed resource has a different %s contract", field)
		}
	}
	return true, nil
}

func isMeshPolicy(o *unstructured.Unstructured) bool {
	gvk := o.GroupVersionKind()
	if gvk.Group == "policy.linkerd.io" {
		return true
	}
	if gvk.Group != "gateway.networking.k8s.io" {
		return false
	}
	refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "parentRefs")
	for _, ref := range refs {
		parent, _ := ref.(map[string]any)
		if parent["group"] == "policy.linkerd.io" || parent["kind"] == "Service" && (parent["group"] == nil || parent["group"] == "") {
			return true
		}
	}
	return false
}
func (r *meshOwnershipRenderer) handoff(k meshResourceKey) observation.Review {
	_, tracked := r.previous[k]
	return observation.Review{Check: "helm-handoff", Kind: k.kind, Name: k.name, Namespace: k.namespace, Release: r.release, ReleaseNamespace: r.namespace, Tracked: tracked}
}

func (r *meshOwnershipRenderer) owns(current *unstructured.Unstructured) bool {
	annotations := current.GetAnnotations()
	return current.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
		annotations["meta.helm.sh/release-name"] == r.release && annotations["meta.helm.sh/release-namespace"] == r.namespace
}

func (r *meshOwnershipRenderer) managedMeshResource(key meshResourceKey) bool {
	tenant, tenantRelease := strings.CutPrefix(r.namespace, "user-space-")
	if key.group == "policy.linkerd.io" || key.group == "gateway.networking.k8s.io" && key.kind == "HTTPRoute" {
		if key.kind != "Server" && key.kind != "HTTPRoute" && key.kind != "MeshTLSAuthentication" && key.kind != "AuthorizationPolicy" {
			return false
		}
		if key.namespace != "" && key.namespace != r.namespace &&
			!(r.namespace == "os-framework" && (key.namespace == "os-gateway" || key.namespace == "os-mesh")) &&
			!(tenantRelease && key.namespace == "user-system-"+tenant) &&
			!(tenantRelease && key.namespace == "os-framework" &&
				(key.name == "launcher-api-"+tenant || key.name == "bfl-list-"+tenant || key.name == "vault-rpc-"+tenant)) {
			return false
		}
		for _, prefix := range []string{"activation-", "app-env-", "app-gateway-", "app-service-", "bfl-", "control-hub-", "launcher-api-", "market-", "nonce-", "settings-", "systemserver-", "user-apps-", "users-", "vault-"} {
			if strings.HasPrefix(key.name, prefix) {
				return true
			}
		}
	}
	if r.namespace != "os-framework" {
		return tenantRelease && key.group == "" && key.kind == "ServiceAccount" &&
			(key.namespace == "" || key.namespace == r.namespace) && (key.name == "bfl-login" || key.name == "bfl-cert-refresh")
	}
	switch key.kind {
	case "Namespace":
		return key.group == "" && (key.name == "os-app-access" || key.name == "os-mesh" || key.name == "os-gateway" || key.name == "os-network")
	case "ConfigMap":
		return key.group == "" && (key.name == "app-access-runtime" || key.name == "l4-app-gateway-mtls")
	case "Service":
		return key.group == "" && key.namespace == "os-gateway" && key.name == "app-gateway-l4-mtls"
	case "ClientTrafficPolicy":
		return key.group == "gateway.envoyproxy.io" && key.namespace == "os-gateway" &&
			(key.name == "app-gateway-l4-entry-mtls" || key.name == "app-gateway-l4-authz-mtls")
	case "NetworkPolicy":
		if key.group != "networking.k8s.io" {
			return false
		}
		switch key.name {
		case "olares-platform-gateway-jwks-egress", "app-gateway-caller-jwt-jwks-egress":
			return key.namespace == "os-gateway"
		case "olares-platform-linkerd-ingress":
			return key.namespace == "os-gateway" || key.namespace == "os-mesh"
		}
		return false
	case "ValidatingWebhookConfiguration":
		return key.group == "admissionregistration.k8s.io" && key.name == "olares-app-access-catalog"
	case "ServiceAccount":
		return key.group == "" && (key.name == "app-access-controller" || key.name == "bfl-vault")
	case "ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding":
		return key.group == "rbac.authorization.k8s.io" &&
			(strings.HasPrefix(key.name, "olares:app-access:") || strings.HasPrefix(key.name, "olares-entry-mtls-") ||
				strings.HasPrefix(key.name, "olares-l4-system-entry-") || key.name == "linkerd-pki-guardian-entry")
	case "CustomResourceDefinition":
		return key.group == "apiextensions.k8s.io" && strings.HasSuffix(key.name, ".access.olares.io")
	case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
		return key.group == "admissionregistration.k8s.io" &&
			(strings.HasPrefix(key.name, "olares-access-") || strings.HasPrefix(key.name, "olares-entry-mtls-") ||
				key.name == "olares-l4-authz-route-writer" || key.name == "olares-http-mesh-pods" ||
				key.name == "olares-market-backend-mtls-pods" || key.name == "olares-app-service-api-mtls-pods")
	}
	return false
}

func meshOwnershipContractMatches(key meshResourceKey, field string, desired, live any, strictAuth bool) bool {
	if reflect.DeepEqual(desired, live) {
		return true
	}
	if field == "webhooks" && key.kind == "ValidatingWebhookConfiguration" {
		return catalogWebhookContractMatches(desired, live)
	}
	if field != "spec" {
		return false
	}
	wantSpec, wantOK := desired.(map[string]any)
	liveSpec, liveOK := live.(map[string]any)
	if !wantOK || !liveOK {
		return false
	}
	wantSpec = cloneMeshSpec(wantSpec)
	liveSpec = cloneMeshSpec(liveSpec)
	switch key.kind {
	case "Service":
		for _, field := range []string{"clusterIP", "clusterIPs", "ipFamilies", "ipFamilyPolicy"} {
			if _, explicit := wantSpec[field]; !explicit {
				delete(liveSpec, field)
			}
		}
		ignoreMeshDefault(wantSpec, liveSpec, "internalTrafficPolicy", "Cluster")
		ignoreMeshDefault(wantSpec, liveSpec, "sessionAffinity", "None")
	case "CustomResourceDefinition":
		ignoreMeshDefault(wantSpec, liveSpec, "conversion", map[string]any{"strategy": "None"})
		removeEmptyRequired(wantSpec["versions"])
	case "ValidatingAdmissionPolicy":
		if liveMatch, ok := liveSpec["matchConstraints"].(map[string]any); ok {
			wantMatch, _ := wantSpec["matchConstraints"].(map[string]any)
			ignoreMeshMatchDefaults(wantMatch, liveMatch)
		}
		if key.name == "olares-http-mesh-pods" && !strictAuth {
			return reflect.DeepEqual(wantSpec, liveSpec) || legacyAuthGuardMatches(wantSpec, liveSpec)
		}
	case "MeshTLSAuthentication":
		if tenant, found := strings.CutPrefix(key.name, "market-app-progress-"); found {
			proxy := map[string]any{"kind": "ServiceAccount", "name": "bytetrade-sys-ops", "namespace": "user-system-" + tenant}
			market := map[string]any{"kind": "ServiceAccount", "name": "market-sa", "namespace": "os-framework"}
			if reflect.DeepEqual(wantSpec["identityRefs"], []any{proxy}) &&
				reflect.DeepEqual(liveSpec["identityRefs"], []any{proxy, market}) {
				liveSpec["identityRefs"] = []any{proxy}
			}
		}
	case "AuthorizationPolicy":
		if key.name == "systemserver-nonce" && strings.HasPrefix(key.namespace, "user-system-") {
			identity := map[string]any{"group": "policy.linkerd.io", "kind": "MeshTLSAuthentication", "name": "systemserver-nonce"}
			network := map[string]any{"group": "policy.linkerd.io", "kind": "NetworkAuthentication", "name": "systemserver-nonce-auth-pod"}
			if reflect.DeepEqual(wantSpec["requiredAuthenticationRefs"], []any{identity}) &&
				reflect.DeepEqual(liveSpec["requiredAuthenticationRefs"], []any{identity, network}) {
				// Linkerd requires all refs to match. Retain the deployment's
				// additional network constraint alongside the same workload identity.
				liveSpec["requiredAuthenticationRefs"] = []any{identity}
			}
		}
	}
	return reflect.DeepEqual(wantSpec, liveSpec)
}

func cloneMeshSpec(spec map[string]any) map[string]any {
	return (&unstructured.Unstructured{Object: spec}).DeepCopy().Object
}

func ignoreMeshDefault(desired, live map[string]any, key string, value any) {
	if _, explicit := desired[key]; !explicit && reflect.DeepEqual(live[key], value) {
		delete(live, key)
	}
}

func ignoreMeshMatchDefaults(desired, live map[string]any) {
	ignoreMeshDefault(desired, live, "matchPolicy", "Equivalent")
	ignoreMeshDefault(desired, live, "objectSelector", map[string]any{})
	ignoreMeshDefault(desired, live, "namespaceSelector", map[string]any{})
}

func removeEmptyRequired(value any) {
	switch node := value.(type) {
	case map[string]any:
		if required, ok := node["required"].([]any); ok && len(required) == 0 {
			delete(node, "required")
		}
		for _, child := range node {
			removeEmptyRequired(child)
		}
	case []any:
		for _, child := range node {
			removeEmptyRequired(child)
		}
	}
}

// app-admission switches the destination and CA together after a verified probe.
// Helm must leave a compatible legacy destination alone until that switch.
func retainLegacyCatalogEndpoint(desired, live *unstructured.Unstructured) {
	webhooks, _, _ := unstructured.NestedSlice(desired.Object, "webhooks")
	if len(webhooks) != 1 {
		return
	}
	hook, ok := webhooks[0].(map[string]any)
	if !ok {
		return
	}
	service, found, err := unstructured.NestedMap(hook, "clientConfig", "service")
	if err != nil || !found || service["name"] != "app-admission" || service["namespace"] != "os-framework" ||
		service["path"] != "/app-service/v1/access/catalog/validate" || service["port"] != int64(8433) {
		return
	}
	service["name"] = "app-service"
	if err := unstructured.SetNestedMap(hook, service, "clientConfig", "service"); err != nil {
		return
	}
	if catalogWebhookContractMatches(webhooks, live.Object["webhooks"]) {
		desired.Object["webhooks"] = webhooks
	}
}

func catalogWebhookContractMatches(desired, live any) bool {
	wantHooks, wantOK := desired.([]any)
	liveHooks, liveOK := live.([]any)
	if !wantOK || !liveOK || len(wantHooks) != 1 || len(liveHooks) != 1 {
		return false
	}
	want, wantOK := wantHooks[0].(map[string]any)
	got, liveOK := liveHooks[0].(map[string]any)
	if !wantOK || !liveOK || want["name"] != "catalog.access.olares.io" {
		return false
	}
	got = cloneMeshSpec(got)
	ignoreMeshMatchDefaults(want, got)
	if cfg, ok := got["clientConfig"].(map[string]any); ok {
		wantCfg, _ := want["clientConfig"].(map[string]any)
		// CA is written by the webhook certificate owner.
		if _, hasCA := wantCfg["caBundle"]; !hasCA {
			delete(cfg, "caBundle")
		}
	}
	return reflect.DeepEqual(want, got)
}

func legacyAuthGuardMatches(desired, live map[string]any) bool {
	// Older installations lack only the optional strict Auth profile. Keep
	// their external guard in place while its corresponding workload is off.
	const authBranch = "\n|| (request.namespace == 'os-framework' &&"
	matches, ok := desired["matchConditions"].([]any)
	if !ok || len(matches) != 1 {
		return false
	}
	match, ok := matches[0].(map[string]any)
	if !ok || match["name"] != "enrolled-http-pod" {
		return false
	}
	expression, _ := match["expression"].(string)
	prefix, suffix, found := strings.Cut(expression, authBranch)
	if !found || !strings.Contains(suffix, "traffic.olares.io/auth-backend-http") {
		return false
	}
	match["expression"] = strings.TrimSpace(prefix)
	variables, varsOK := desired["variables"].([]any)
	validations, limitsOK := desired["validations"].([]any)
	if !varsOK || !limitsOK {
		return false
	}
	baseVars := make([]any, 0, len(variables))
	for _, value := range variables {
		v, ok := value.(map[string]any)
		if !ok {
			return false
		}
		if v["name"] == "strictAuthBackend" {
			continue
		}
		if v["name"] == "inboundPolicy" {
			expr, _ := v["expression"].(string)
			v["expression"] = strings.Replace(expr, " || variables.strictAuthBackend", "", 1)
		}
		baseVars = append(baseVars, v)
	}
	baseValidations := make([]any, 0, len(validations))
	for _, value := range validations {
		v, ok := value.(map[string]any)
		if !ok {
			return false
		}
		if v["message"] != "Strict Authelia Pods require their registered workload identity and native proxy." {
			baseValidations = append(baseValidations, v)
		}
	}
	desired["variables"] = baseVars
	desired["validations"] = baseValidations
	return reflect.DeepEqual(desired, live)
}
