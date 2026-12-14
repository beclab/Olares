package platform

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/json"
)

var ServiceResource = schema.GroupVersionResource{Group: Resource.Group, Version: Resource.Version, Resource: "servicetrafficpolicies"}
var ChangeResource = schema.GroupVersionResource{Group: Resource.Group, Version: Resource.Version, Resource: "platformtrafficchanges"}

type document = map[string]any

// Assign the whole listener to one receiver. Shared identity and transport
// inventories stay in the platform baseline, never in a tenant's document.
func receiver(key string) (string, error) {
	switch key {
	case "desktop-settings", "infisical-vault", "infisical-events", "infisical_mesh", "infisical-provider-secrets",
		"infisical-user-events", "infisical-integration-secrets", "os-protected.infisical-integration-reader-8080",
		"os-protected.infisical-service-8080", "tenant-system.secret-28080":
		return "secrets", nil
	case "files-desktop-http", "files-backend-http", "os-framework.files-desktop-8189", "os-framework.files-service-80",
		"files-private", "files-settings", "files-desktop", "files-share", "files-client":
		return "files", nil
	case "integration_mesh", "os-protected.integration-api-8090", "integration-space-account", "integration-backup-password":
		return "integration", nil
	case "market", "market-backend", "market-chart-repository", "market-directory", "market-desktop-read", "market-desktop-write",
		"market-chart", "os-framework.appstore-service-82", "os-framework.appstore-svc-81":
		return "market", nil
	case "auth-backend-http", "tenant-auth-proxy", "os-framework.authelia-backend-9091", "os-framework.authelia-backend-9091-named",
		"tenant-space.authelia-svc-80", "tenant-system.authelia-backend-9091", "tenant-system.authelia-backend-provider-28080":
		return "auth", nil
	case "monitoring-desktop", "monitoring-desktop-read", "os-framework.monitoring-server-80",
		"kubesphere-monitoring-system.kube-state-metrics-8443", "kubesphere-monitoring-system.kube-state-metrics-9443",
		"kubesphere-monitoring-system.prometheus-operated-9090":
		return "monitoring", nil
	case "vault-public-rpc", "bfl-vault-rpc-mtls", "os-framework.vault-server-3000", "tenant-system.vault-server-3000", "os-framework.vault-server-3000-legacy":
		return "vault", nil
	case "tenant-space.bfl-80", "bfl-api-mtls":
		return "bfl", nil
	case "wizard-http":
		return "wizard", nil
	case "tapr-http":
		return "tapr", nil
	case "headscale", "os-network.headscale-desktop-8002":
		return "headscale", nil
	case "kube-system.hami-webui-3000":
		return "hami", nil
	case "market-status", "market-bootstrap", "app-service-market", "desktop-headscale", "desktop-hami",
		"app-service-api", "tenant-progress", "tenant-environment-writer", "tenant-provisioner", "settings-user", "tenant-settings",
		"gateway-settings", "legacy-user-apps", "os-framework.app-service-6755", "tenant-system.app-service-28080", "tenant-bfl-list",
		"app-service-settings", "bfl-app-list-mtls", "bfl-tenant-api-mtls":
		return "app-service", nil
	case "systemserver-api", "kubesphere-system.ks-apiserver-80", "os-framework.backup-server-8082",
		"os-gateway.app-gateway-l4-mtls-8443", "os-gateway.app-gateway-l4-mtls-9444", "os-gateway.envoy-gateway-18000",
		"os-platform.citus-headless-5432", "os-platform.zot-5000", "os-platform.zot-8080", "os-platform.fsnotify-svc-5079",
		"os-platform.lldap-service-17170", "os-platform.lldap-service-3890", "os-platform.middleware-service-80", "os-platform.nats-4222",
		"os-platform.redis-cluster-proxy-6379", "tenant-systemserver", "catalog-probe", "gateway-callers",
		"gateway-jwks-ingress", "linkerd-discovery", "linkerd-identity", "middleware-native", "access-internal-gateway", "activation-mesh",
		"l4-mtls-channel", "nonce-mesh", "provider-mesh", "system-app-frontends":
		return "platform", nil
	}
	return "", fmt.Errorf("unassigned release receiver %s", key)
}

func grouped(k string) bool {
	switch k {
	case "listeners", "ingressManifests", "meshManifests", "frameworkHTTP", "transportServices", "receiverHTTP":
		return true
	}
	return false
}

func splitDefaults() (map[string]document, error) {
	seed, err := Seed()
	if err != nil {
		return nil, err
	}
	spec := seed.Object["spec"].(document)
	raw, err := json.Marshal(rules.ReleaseReceivers())
	if err != nil {
		return nil, err
	}
	var http document
	if err = json.Unmarshal(raw, &http); err != nil {
		return nil, err
	}
	spec["receiverHTTP"] = http
	out := map[string]document{}
	part := func(id string) document {
		if out[id] == nil {
			out[id] = document{"service": id, "rules": document{}}
		}
		return out[id]["rules"].(document)
	}
	for k, v := range spec {
		if grouped(k) {
			rows, ok := v.(document)
			if !ok || len(rows) == 0 {
				return nil, fmt.Errorf("empty group %s", k)
			}
			for key, row := range rows {
				owner, err := receiver(key)
				if err != nil {
					return nil, err
				}
				p := part(owner)
				if p[k] == nil {
					p[k] = document{}
				}
				p[k].(document)[key] = row
			}
			continue
		}
		id := "platform"
		switch k {
		case "activation":
			id = "vault"
		case "authCallers", "tenantAuth":
			id = "auth"
		case "marketOperations":
			id = "app-service"
		case "legacyMarketPrefix":
			id = "market"
		case "legacyTAPR":
			id = "tapr"
		case "files":
			id = "files"
		case "wizardBootstrap":
			id = "wizard"
		case "defaultApproval", "staticIngress", "namespaceTransport", "clusterUDP", "releaseMesh", "protectedHTTP", "callers",
			"frameworkPrincipals", "transportWorkloads", "legacyProxyServices", "nativeIngressPolicies", "transportFlows", "transportWebhooks",
			"transportApiClients", "middleware":
		default:
			return nil, fmt.Errorf("unassigned platform field %s", k)
		}
		part(id)[k] = v
	}
	return out, nil
}

// The embedded release defines the maximum privileges. Never compile arbitrary
// user-supplied native objects, identity selectors or header transformations.
var reviewed = sync.OnceValues(splitDefaults)

func serviceNames() ([]string, error) {
	parts, err := reviewed()
	return slices.Sorted(maps.Keys(parts)), err
}

func collect(service string, spec, merged document) error {
	limits, err := reviewed()
	if err != nil {
		return err
	}
	baseline, ok := limits[service]
	if !ok || len(spec) != 2 || spec["service"] != service {
		return fmt.Errorf("unexpected receiver %q", service)
	}
	fields, _ := spec["rules"].(document)
	allowed := baseline["rules"].(document)
	if len(fields) != len(allowed) {
		return fmt.Errorf("incomplete rules for %s", service)
	}
	for k, v := range fields {
		limit, ok := allowed[k]
		if !ok {
			return fmt.Errorf("unauthorized rule family %s", k)
		}
		if !grouped(k) {
			if !reflect.DeepEqual(v, limit) {
				return fmt.Errorf("unapproved change to %s/%s", service, k)
			}
			merged[k] = v
			continue
		}
		rows, _ := v.(document)
		approved := limit.(document)
		if len(rows) != len(approved) {
			return fmt.Errorf("incomplete %s/%s", service, k)
		}
		if merged[k] == nil {
			merged[k] = document{}
		}
		dest := merged[k].(document)
		for name, row := range rows {
			max, found := approved[name]
			if !found || dest[name] != nil {
				return fmt.Errorf("invalid owner of %s/%s", k, name)
			}
			switch k {
			case "receiverHTTP", "frameworkHTTP":
				// Only an ordered subset of this receiver's reviewed operations.
				ops, valid := row.([]any)
				if !valid || ops == nil {
					return fmt.Errorf("invalid operations")
				}
				rest := max.([]any)
				for _, op := range ops {
					idx := slices.IndexFunc(rest, func(v any) bool { return reflect.DeepEqual(v, op) })
					if idx < 0 {
						return fmt.Errorf("operation outside %s/%s", service, name)
					}
					rest = rest[idx+1:]
				}
			default:
				if !reflect.DeepEqual(max, row) {
					return fmt.Errorf("unapproved profile %s/%s", service, name)
				}
			}
			dest[name] = row
		}
	}
	return nil
}

func compileServices(names []string, get func(string) (string, bool)) (*rules.Revision, error) {
	merged := document{}
	for _, id := range names {
		raw, ok := get(id)
		if !ok {
			return nil, fmt.Errorf("missing receiver %s", id)
		}
		var spec document
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			return nil, err
		}
		if err := collect(id, spec, merged); err != nil {
			return nil, err
		}
	}
	if merged["receiverHTTP"] == nil {
		return nil, fmt.Errorf("missing receiver inventory")
	}
	rev, _, err := Compile(&unstructured.Unstructured{Object: document{"spec": merged}})
	return rev, err
}

func policy(kind, name string, spec document) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: document{"apiVersion": Resource.GroupVersion().String(), "kind": kind, "metadata": document{"name": name}, "spec": spec}}
}

// Delivery contains canonical release documents, with no cluster identifiers.
func Delivery() (map[string]string, error) {
	parts, err := reviewed()
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(parts))
	result := map[string]string{}
	refs := []any{}
	total := 0
	add := func(id string, o *unstructured.Unstructured) error {
		b, err := o.MarshalJSON()
		if err != nil {
			return err
		}
		total += len(b)
		if len(b) > bundle.MaxSpecBytes || total > bundle.MaxBundleBytes {
			return fmt.Errorf("delivery exceeds budget at %s (%d bytes, total %d)", id, len(b), total)
		}
		result[id] = string(b)
		return nil
	}
	for _, id := range names {
		spec := runtime.DeepCopyJSON(parts[id])
		digest, err := bundle.ServiceDigest(spec)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", id, err)
		}
		name := id + "-v1"
		refs = append(refs, document{"service": id, "name": name, "digest": digest})
		if err = add(id, policy("ServiceTrafficPolicy", name, spec)); err != nil {
			return nil, err
		}
	}
	if len(refs) == 0 || len(refs) > bundle.MaxServices {
		return nil, fmt.Errorf("invalid release service count")
	}
	if err = add("root", policy("PlatformTrafficPolicy", Name, document{"defaultDeny": true, "services": refs})); err != nil {
		return nil, err
	}
	return result, nil
}
