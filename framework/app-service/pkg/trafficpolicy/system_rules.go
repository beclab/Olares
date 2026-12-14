package trafficpolicy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const accessNamespace = "os-app-access"

var accessAPI = schema.GroupVersion{Group: "access.olares.io", Version: "v1alpha1"}

func objectRef(o meta.Object) map[string]any {
	return map[string]any{"name": o.GetName(), "uid": string(o.GetUID())}
}
func systemObject(kind, name string, spec map[string]any) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	o.SetGroupVersionKind(accessAPI.WithKind(kind))
	o.SetNamespace(accessNamespace)
	o.SetName(name)
	return o
}

// ensureRecord never overwrites an immutable binding or resets a revoked grant.
func ensureRecord(ctx context.Context, api dynamic.ResourceInterface, want *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	live, err := api.Get(ctx, want.GetName(), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		live, err = api.Create(ctx, want, meta.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			live, err = api.Get(ctx, want.GetName(), meta.GetOptions{})
		}
	}
	if err != nil {
		return nil, err
	}
	if live.GetUID() == "" || live.GetDeletionTimestamp() != nil {
		return nil, fmt.Errorf("%s %s has no live identity", live.GetKind(), live.GetName())
	}
	return live, nil
}

func capabilityRecord(c *systemrules.Catalog) *unstructured.Unstructured {
	var capabilities []any
	for _, route := range c.Routes {
		capabilities = append(capabilities, map[string]any{"id": route.Name, "serviceKey": route.Service, "portName": route.PortName, "protocol": "HTTP", "rules": route.Rules()})
	}
	spec := map[string]any{"release": map[string]any{"applicationId": "olares-activation", "publisherId": "olares", "version": strconv.FormatInt(c.Revision, 10), "artifactDigest": c.Digest}, "reviewRef": "olares-platform-policy", "capabilities": capabilities}
	return systemObject("AppCapabilitySet", "system-activation-"+c.Digest[7:31], spec)
}

func (r *releaseMeshReconciler) systemCapabilities(ctx context.Context) (*unstructured.Unstructured, error) {
	want := capabilityRecord(r.system)
	live, err := ensureRecord(ctx, r.api.Resource(accessAPI.WithResource("appcapabilitysets")).Namespace(accessNamespace), want)
	if err == nil && !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
		return nil, fmt.Errorf("published system capability set differs from installer catalog")
	}
	return live, err
}

func (r *releaseMeshReconciler) nativeEndpoint(ctx context.Context, nsName string, e systemrules.Endpoint) (map[string]any, *apps.Deployment, error) {
	var ns core.Namespace
	if err := r.reader.Get(ctx, client.ObjectKey{Name: nsName}, &ns); err != nil {
		return nil, nil, err
	}
	var sa core.ServiceAccount
	if err := r.reader.Get(ctx, client.ObjectKey{Namespace: nsName, Name: e.Account}, &sa); err != nil {
		return nil, nil, err
	}
	var dep apps.Deployment
	if e.Deployment != "" {
		if err := r.reader.Get(ctx, client.ObjectKey{Namespace: nsName, Name: e.Deployment}, &dep); err != nil {
			return nil, nil, err
		}
	} else {
		var ds apps.DeploymentList
		if err := r.reader.List(ctx, &ds, client.InNamespace(nsName), client.MatchingLabels(e.Selector)); err != nil {
			return nil, nil, err
		}
		if len(ds.Items) != 1 {
			return nil, nil, fmt.Errorf("system source %s/%s must resolve to one Deployment", nsName, e.Account)
		}
		dep = ds.Items[0]
	}
	if ns.UID == "" || sa.UID == "" || dep.UID == "" || ns.DeletionTimestamp != nil || sa.DeletionTimestamp != nil || dep.DeletionTimestamp != nil || dep.Spec.Template.Spec.ServiceAccountName != sa.Name || dep.Spec.Template.Spec.HostNetwork {
		return nil, nil, fmt.Errorf("invalid live system identity %s/%s", nsName, e.Account)
	}
	ref := objectRef(&dep)
	ref["kind"] = "Deployment"
	return map[string]any{"namespaceRef": objectRef(&ns), "workload": ref, "instanceRef": ref, "serviceAccount": objectRef(&sa)}, &dep, nil
}

func (r *releaseMeshReconciler) systemTarget(ctx context.Context, ns string, route systemrules.Route, caps *unstructured.Unstructured) (map[string]any, error) {
	receiver := r.system.Receiver
	selector := map[string]string{"app": "systemserver"}
	if route.Receiver != "" {
		receiver = r.system.Receivers[route.Receiver]
		selector = receiver.Selector
	}
	target, d, err := r.nativeEndpoint(ctx, ns, receiver)
	if err != nil {
		return nil, err
	}
	var svc core.Service
	if err := r.reader.Get(ctx, client.ObjectKey{Namespace: ns, Name: route.Service}, &svc); err != nil {
		return nil, err
	}
	if svc.UID == "" || svc.DeletionTimestamp != nil || svc.Spec.Type == core.ServiceTypeExternalName || len(svc.Spec.Selector) == 0 || d.Spec.Selector == nil || len(d.Spec.Selector.MatchExpressions) != 0 || !maps.Equal(svc.Spec.Selector, d.Spec.Selector.MatchLabels) || !maps.Equal(svc.Spec.Selector, selector) {
		return nil, fmt.Errorf("unexpected receiver for %s/%s", ns, svc.Name)
	}
	if route.Receiver != "" && (svc.Spec.Type != core.ServiceTypeClusterIP || len(svc.Spec.ExternalIPs) != 0) {
		return nil, fmt.Errorf("native receiver %s/%s must be an internal ClusterIP", ns, svc.Name)
	}
	declared := false
	for _, ct := range d.Spec.Template.Spec.Containers {
		for _, p := range ct.Ports {
			if p.Name == route.PortName && p.ContainerPort == int32(route.Port) && (p.Protocol == "" || p.Protocol == core.ProtocolTCP) {
				declared = true
			}
		}
	}
	portOK := slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool {
		return (route.Receiver == "" || p.Name == route.PortName) && int64(p.Port) == route.Port && (p.Protocol == "" || p.Protocol == core.ProtocolTCP) && ((p.TargetPort.Type == intstr.Int && (int64(p.TargetPort.IntVal) == route.Port || p.TargetPort.IntVal == 0)) || (p.TargetPort.Type == intstr.String && p.TargetPort.StrVal == route.PortName))
	})
	if !declared || !portOK {
		return nil, fmt.Errorf("system listener differs from reviewed port %s/%s", ns, route.PortName)
	}
	service := objectRef(&svc)
	service["servicePort"] = route.Port
	service["containerPort"] = route.Port
	target["service"] = service
	target["capabilitySetRef"] = objectRef(caps)
	target["capabilityId"] = route.Name
	return target, nil
}

type systemObservation struct {
	grant  *unstructured.Unstructured
	active bool
	reason string
}

const systemTargetLabel = "access.olares.io/system-target"

func (r *releaseMeshReconciler) expectedGrant(ns string, route systemrules.Route, src systemrules.Endpoint, source, target map[string]any) *unstructured.Unstructured {
	profile := map[string]any{"workloadClass": "System", "ownership": "Platform"}
	scope := map[string]any{"relation": "SystemDefault", "delivery": "Direct", "userContext": "WorkloadOnly", "sourceProfile": profile, "targetProfile": profile}
	ref := map[string]any{"ruleId": route.Name, "revision": r.system.Revision, "catalogDigest": r.system.Digest}
	binding := map[string]any{"systemRuleRef": ref, "accessScope": scope, "source": source, "target": target}
	uid, _, _ := unstructured.NestedString(target, "namespaceRef", "uid")
	if route.Receiver != "" {
		// Native receivers are shared. Bind one durable grant per source namespace incarnation.
		uid, _, _ = unstructured.NestedString(source, "namespaceRef", "uid")
	}
	name := "system-" + uid + "." + route.Name + "." + src.Account
	want := systemObject("AppAccessPolicy", name, map[string]any{"desiredState": "Active", "binding": binding})
	want.SetLabels(map[string]string{systemTargetLabel: ns})
	return want
}

func (r *releaseMeshReconciler) systemGrant(ctx context.Context, ns string, route systemrules.Route, src systemrules.Endpoint, source, target map[string]any, revoked map[string]bool) (systemObservation, error) {
	want := r.expectedGrant(ns, route, src, source, target)
	name := want.GetName()
	binding := want.Object["spec"].(map[string]any)["binding"].(map[string]any)
	api := r.api.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace)
	live, err := ensureRecord(ctx, api, want)
	if err != nil {
		return systemObservation{}, err
	}
	if revoked[name] {
		return systemObservation{live, false, "Revoked"}, nil
	}
	previous, _, _ := unstructured.NestedString(live.Object, "spec", "binding", "systemRuleRef", "catalogDigest")
	if previous != r.system.Digest {
		// A rule edit may select a new immutable capability. Never use that
		// edit to rebind an existing grant to a recreated SA or workload.
		for _, side := range []string{"source", "target"} {
			before, _, _ := unstructured.NestedMap(live.Object, "spec", "binding", side)
			after := binding[side].(map[string]any)
			for _, key := range []string{"namespaceRef", "instanceRef", "workload", "serviceAccount"} {
				if !reflect.DeepEqual(before[key], after[key]) {
					return systemObservation{live, false, "BindingChanged"}, nil
				}
			}
		}
		want.SetName(name + "." + r.system.Digest[7:31])
		live, err = ensureRecord(ctx, api, want)
		if err != nil {
			return systemObservation{}, err
		}
	}
	observed, _, _ := unstructured.NestedMap(live.Object, "spec", "binding")
	state, _, _ := unstructured.NestedString(live.Object, "spec", "desiredState")
	switch {
	case state == "Revoked":
		return systemObservation{live, false, "Revoked"}, nil
	case state != "Active" || !reflect.DeepEqual(observed, binding):
		return systemObservation{live, false, "BindingChanged"}, nil
	default:
		return systemObservation{live, true, "Applied"}, nil
	}
}

func (r *releaseMeshReconciler) systemRouteInputs(ctx context.Context, space, ns string) ([]map[string]any, []systemObservation, error) {
	if r.system == nil {
		return nil, nil, nil
	}
	scope := ns
	native := r.nativeMode()
	if native {
		scope = space
	}
	if r.system.Digest == "" {
		states, err := r.unresolvedSystem(ctx, scope, nil)
		return nil, states, err
	}
	prior, err := r.api.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace).List(ctx, meta.ListOptions{LabelSelector: systemTargetLabel + "=" + scope})
	if err != nil {
		return nil, nil, err
	}
	revoked := map[string]bool{}
	for i := range prior.Items {
		o := &prior.Items[i]
		state, _, _ := unstructured.NestedString(o.Object, "spec", "desiredState")
		if state == "Revoked" {
			parts := strings.Split(o.GetName(), ".")
			if len(parts) == 3 || len(parts) == 4 {
				revoked[strings.Join(parts[:3], ".")] = true
			}
		}
	}
	caps, catalogErr := r.systemCapabilities(ctx)
	var routes []map[string]any
	var states []systemObservation
	observed := map[string]bool{}
	sources := map[string]map[string]any{}
	result := catalogErr
	for _, route := range r.system.Routes {
		global := space == "os-framework"
		if native && !slices.ContainsFunc(route.Sources, func(id string) bool { return global == (r.system.Sources[id].Namespace != "tenant") }) {
			continue
		}
		var accounts []map[string]string
		if catalogErr == nil {
			target, err := r.systemTarget(ctx, ns, route, caps)
			if err != nil {
				result = errors.Join(result, err)
			} else {
				for _, id := range route.Sources {
					src := r.system.Sources[id]
					if native && global != (src.Namespace != "tenant") {
						continue
					}
					source := sources[id]
					if source == nil {
						var err error
						source, _, err = r.nativeEndpoint(ctx, src.SourceNamespace(space), src)
						if err != nil {
							result = errors.Join(result, err)
							continue
						}
						sources[id] = source
					}
					s, err := r.systemGrant(ctx, scope, route, src, source, target, revoked)
					if err != nil {
						result = errors.Join(result, err)
						continue
					}
					states = append(states, s)
					observed[s.grant.GetName()] = true
					if s.active {
						accounts = append(accounts, map[string]string{"namespace": src.SourceNamespace(space), "name": src.Account})
					}
				}
			}
		}
		routes = append(routes, route.MeshRoute(accounts))
	}
	missing := r.unresolvedRecords(scope, observed, prior)
	return routes, append(states, missing...), result
}

func (r *releaseMeshReconciler) unresolvedSystem(ctx context.Context, ns string, observed map[string]bool) ([]systemObservation, error) {
	api := r.api.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace)
	prior, err := api.List(ctx, meta.ListOptions{LabelSelector: systemTargetLabel + "=" + ns})
	if err != nil {
		return nil, err
	}
	return r.unresolvedRecords(ns, observed, prior), nil
}

func (r *releaseMeshReconciler) unresolvedRecords(ns string, observed map[string]bool, prior *unstructured.UnstructuredList) []systemObservation {
	var states []systemObservation
	for i := range prior.Items {
		p := &prior.Items[i]
		bound, _, _ := unstructured.NestedString(p.Object, "spec", "binding", "target", "namespaceRef", "name")
		_, system, _ := unstructured.NestedMap(p.Object, "spec", "binding", "systemRuleRef")
		if !observed[p.GetName()] && system && (bound == ns || (r.nativeMode() && bound == "os-framework")) {
			reason := "Unresolved"
			if state, _, _ := unstructured.NestedString(p.Object, "spec", "desiredState"); state == "Revoked" {
				reason = "Revoked"
			}
			states = append(states, systemObservation{p, false, reason})
		}
	}
	return states
}

// Record completion only after all mesh writes in this pass have succeeded.
func (r *releaseMeshReconciler) observeSystem(ctx context.Context, states []systemObservation) error {
	api := r.api.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace)
	var result error
	for _, s := range states {
		o := s.grant
		state := "False"
		if s.active {
			state = "True"
		}
		conditions, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
		if len(conditions) == 1 {
			old, _ := conditions[0].(map[string]any)
			if old["type"] == "Projected" && old["status"] == state && old["reason"] == s.reason && old["observedGeneration"] == o.GetGeneration() {
				continue
			}
		}
		o.Object["status"] = map[string]any{"observedGeneration": o.GetGeneration(), "conditions": []any{map[string]any{"type": "Projected", "status": state, "reason": s.reason, "observedGeneration": o.GetGeneration(), "message": "Observed release mesh projection", "lastTransitionTime": time.Now().UTC().Format(time.RFC3339)}}}
		_, err := api.UpdateStatus(ctx, o, meta.UpdateOptions{})
		result = errors.Join(result, err)
	}
	return result
}

func nativeActivationObjects(rules []systemrules.Route, resolved []map[string]any, tenant string, global bool) []unstructured.Unstructured {
	accountsByRule := map[string][]map[string]string{}
	for _, item := range resolved {
		name, _ := item["name"].(string)
		accountsByRule[name], _ = item["accounts"].([]map[string]string)
	}
	var out []unstructured.Unstructured
	for _, rule := range rules {
		grant := rule.Grant
		if !global {
			grant += "-" + tenant
		}
		out = append(out, frameworkmesh.ActivationObjects(rule.Parent, rule.MeshName, grant, rule.Matches(), accountsByRule[rule.Name], global)...)
	}
	return out
}
