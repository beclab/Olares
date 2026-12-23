package watchers

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"

	"bytetrade.io/web3os/tapr/pkg/app/application"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
)

func managedEntry() bool { return os.Getenv("TRAFFIC_ENTRY_MTLS") == "true" }

// Admission already verifies the L4 Deployment, image and owner chain. Intersect
// its sorted addresses with live ready Pods. Do not publish an empty replacement
// while a previously advertised proxy is rolling.
func readyEntryIP(pods []core.Pod, hosts string) (string, error) {
	ready := map[string]bool{}
	for i := range pods {
		p := &pods[i]
		if p.DeletionTimestamp != nil || p.Status.Phase != core.PodRunning || !p.Spec.HostNetwork || p.Spec.ServiceAccountName != "l4-bfl-proxy" || p.Status.PodIP != p.Status.HostIP || net.ParseIP(p.Status.PodIP).To4() == nil {
			continue
		}
		for _, c := range p.Status.Conditions {
			if c.Type == core.PodReady && c.Status == core.ConditionTrue {
				ready[p.Status.PodIP] = true
			}
		}
	}
	for _, ip := range strings.Split(hosts, ",") {
		if ready[ip] {
			return ip, nil
		}
	}
	if len(pods) == 0 && hosts == "" {
		return "", nil
	}
	return "", fmt.Errorf("waiting for a registered ready L4 address")
}

// Keep v2 and unrelated namespaces on the legacy path. A managed Shared
// namespace may only override the user-zone wildcard for its exact API hosts.
// In particular, never republish historical application wildcards as API routes.
func managedDNSRoutes(routes, apps []unstructured.Unstructured, passthrough map[string]struct{}) ([]unstructured.Unstructured, []string) {
	var aliases []string
	ordinary := map[string]bool{}
	providers := make(map[string]*application.Application)
	for i := range apps {
		raw := &apps[i]
		ns, _, _ := unstructured.NestedString(raw.Object, "spec", "namespace")
		if ns == "" {
			continue
		}
		if raw.GetLabels()[labelAppShared] != labelAppSharedTrue {
			if raw.GetDeletionTimestamp() == nil {
				ordinary[ns] = true
			}
			continue
		}
		var a application.Application
		_, duplicate := providers[ns]
		if duplicate || raw.GetDeletionTimestamp() != nil || raw.GetUID() == "" || runtime.DefaultUnstructuredConverter.FromUnstructured(raw.Object, &a) != nil {
			providers[ns] = nil
			continue
		}
		providers[ns] = &a
	}
	var result []unstructured.Unstructured
	for i := range routes {
		r := &routes[i]
		a, managed := providers[r.GetNamespace()]
		class, _, _ := unstructured.NestedString(r.Object, "spec", "entranceClass")
		if !managed {
			// A deleted Shared installation must not regain a wildcard via
			// the compatibility path while its registries are being collected.
			if ordinary[r.GetNamespace()] || meta.GetControllerOf(r) == nil && class != "application" && class != "shared" {
				result = append(result, *r)
			}
			continue
		}
		if _, skip := passthrough[r.GetNamespace()]; skip {
			klog.Warningf("Shared DNS disabled by namespace passthrough: %s", r.GetNamespace())
			continue
		}
		if a == nil || !registeredDNSRoute(r, a) {
			continue
		}
		if class == "application" {
			// The controller validates the authority list, including custom
			// certificates, before reporting Ready for this generation.
			if a.Spec.Owner != "" && r.GetAnnotations()["gateway.olares.io/extauth-user"] == a.Spec.Owner && r.GetName() == "app-"+strings.ToLower(a.Spec.Appid)+"-"+strings.ToLower(r.GetLabels()[labelSRREntrance]) {
				hosts, _, _ := unstructured.NestedStringSlice(r.Object, "spec", "hostPatterns")
				for _, h := range hosts {
					if validEntryAlias(h) {
						aliases = append(aliases, "\"^"+regexp.QuoteMeta(h)+"\\.$\"")
					}
				}
			}
			continue
		}
		if class != "shared" || !sharedDNSRoute(r, a) {
			continue
		}
		result = append(result, *r)
	}
	return result, aliases
}

func validEntryAlias(host string) bool {
	if !strings.Contains(host, ".") || len(validation.IsDNS1123Subdomain(host)) != 0 || strings.HasSuffix(host, ".shared.olares.com") {
		return false
	}
	return !strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".olares.local")
}

func registeredDNSRoute(r *unstructured.Unstructured, a *application.Application) bool {
	owner := meta.GetControllerOf(r)
	labels := r.GetLabels()
	id := strings.ToLower(a.Spec.Appid)
	mode, _, _ := unstructured.NestedString(r.Object, "spec", "routeMode")
	observed, _, _ := unstructured.NestedInt64(r.Object, "status", "observedGeneration")
	if r.GetUID() == "" || r.GetGeneration() <= 0 || observed != r.GetGeneration() {
		return false
	}
	if r.GetDeletionTimestamp() != nil || id == "" || owner == nil || len(r.GetOwnerReferences()) != 1 || owner.UID != a.UID || owner.Name != a.Name || owner.Kind != "Application" || owner.APIVersion != "app.bytetrade.io/v1alpha1" ||
		mode != srrRouteModeGateway || labels["app.kubernetes.io/managed-by"] != "app-service" || labels[labelSRRAppID] != id || labels[labelSRREntrance] == "" {
		return false
	}
	conditions, _, _ := unstructured.NestedSlice(r.Object, "status", "conditions")
	for _, raw := range conditions {
		c, _ := raw.(map[string]any)
		if c["type"] == "Ready" {
			return c["status"] == "True" && c["observedGeneration"] == observed
		}
	}
	return false
}

func sharedDNSRoute(r *unstructured.Unstructured, a *application.Application) bool {
	id := strings.ToLower(a.Spec.Appid)
	labels := r.GetLabels()
	hosts, _, _ := unstructured.NestedStringSlice(r.Object, "spec", "hostPatterns")
	if len(hosts) != 1 {
		return false
	}
	for i, e := range a.Spec.SharedEntrances {
		if e.Name == "" || e.Name != labels[labelSRREntrance] || r.GetName() != "shared-"+id+"-"+strings.ToLower(e.Name) {
			continue
		}
		prefix := legacySharedEntrancePrefix(id)
		if len(a.Spec.SharedEntrances) > 1 {
			prefix = legacySharedEntranceID(id, i)
		}
		return hosts[0] == prefix+".shared.olares.com"
	}
	return false
}

func watchEntryDNS(w *Watchers, sub *CorefileSRRSubscriber) error {
	// Use one comparable queue key for bursts and tombstones. Rebuild from
	// current snapshots, never from the (possibly deleted) event object.
	for _, resource := range []string{"pods", "namespaces", "services"} {
		informer := w.informerFactory.ForResource(schema.GroupVersionResource{Version: "v1", Resource: resource}).Informer()
		_, err := informer.AddEventHandler(cache.FilteringResourceEventHandler{
			FilterFunc: func(obj any) bool {
				if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
					obj = tomb.Obj
				}
				o, ok := obj.(*unstructured.Unstructured)
				if !ok {
					return false
				}
				switch resource {
				case "pods":
					return o.GetNamespace() == "os-network" && o.GetLabels()["app"] == "l4-bfl-proxy"
				case "namespaces":
					return o.GetName() == "os-app-access"
				default:
					return o.GetNamespace() == appGatewayNamespace && o.GetName() == appGatewayDataService
				}
			}, Handler: sub.HandleEvent(),
		})
		if err != nil {
			return err
		}
	}
	return nil
}
