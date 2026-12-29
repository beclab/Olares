package access

import (
	"context"
	"fmt"
	"maps"
	"strings"

	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
)

const (
	WorkloadKey        = Group + "/workload-uid"
	AccountKey         = Group + "/account-uid"
	AccountNameKey     = Group + "/account-name"
	AppServiceAccount  = "app-service"
	AppServiceJWKSPort = 8444
)

type ReservedWorkload struct {
	Instance    Instance
	Selector    map[string]string
	Creator     string
	CreatorUID  types.UID
	ReplicaSets []types.UID
	Template    *core.PodTemplateSpec

	// Set only for callers registered through a user application request.
	applicationCaller bool
}

var Applications = app.GroupVersion.WithResource("applications")

// Files uses a DaemonSet. Its stable Service and workload share one SA.
func filesIdentity(ns, account string) bool {
	return ns == "os-framework" && account == "files-server"
}

// Lookup the supported controller kinds. A duplicate name is ambiguous even if
// only one of the controllers currently has ready Pods.
func (r Registry) workload(ctx context.Context, i Instance, name string) (ReservedWorkload, error) {
	return r.resolveWorkload(ctx, i, name, nil)
}

func (r Registry) resolveWorkload(ctx context.Context, i Instance, name string, ref *WorkloadRef) (ReservedWorkload, error) {
	var out ReservedWorkload
	k := r.Client
	if name == "" || i.Account == "" || i.Account == "default" || i.NamespaceUID == "" {
		return out, nil
	}
	kind := ""
	if ref != nil {
		if !ref.Static() {
			return out, fmt.Errorf("invalid workload reference")
		}
		name, kind = ref.Name, ref.Kind
	} else {
		// Preserve published registrations from the original catalog.
		switch {
		case i.Namespace == "os-protected" && name == "infisical-service" && i.Account == "infisical-sa":
			name = "infisical-deployment"
		case i.Namespace == "os-framework" && name == "appstore-service" && i.Account == "market-sa":
			name = "market-deployment"
		case filesIdentity(i.Namespace, i.Account):
			if name != "files-service" && name != "files" {
				return out, nil
			}
			name, kind = "files", "DaemonSet"
		}
	}
	d, err := k.AppsV1().Deployments(i.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return out, err
	}
	s, err := k.AppsV1().StatefulSets(i.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return out, err
	}
	var spec *core.PodTemplateSpec
	var selector *metav1.LabelSelector
	var id types.UID
	switch {
	case kind == "DaemonSet":
		if d != nil && d.UID != "" || s != nil && s.UID != "" {
			return out, nil
		}
		ds, e := k.AppsV1().DaemonSets(i.Namespace).Get(ctx, name, metav1.GetOptions{})
		if e != nil {
			return out, absent(e, "apps", "daemonsets", name)
		}
		if ds.UID == "" || ds.DeletionTimestamp != nil || ds.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
			return out, nil
		}
		spec, selector, id = &ds.Spec.Template, ds.Spec.Selector, ds.UID
		out.Creator = "system:serviceaccount:kube-system:daemon-set-controller"
	case (kind == "" || kind == "Deployment") && d != nil && d.UID != "" && d.DeletionTimestamp == nil && (s == nil || s.UID == ""):
		spec, selector, id = &d.Spec.Template, d.Spec.Selector, d.UID
		out.Creator = "system:serviceaccount:kube-system:replicaset-controller"
	case (kind == "" || kind == "StatefulSet") && s != nil && s.UID != "" && s.DeletionTimestamp == nil && (d == nil || d.UID == ""):
		spec, selector, id = &s.Spec.Template, s.Spec.Selector, s.UID
		out.Creator = "system:serviceaccount:kube-system:statefulset-controller"
	default:
		return out, nil
	}
	if i.WorkloadUID != "" && i.WorkloadUID != id || selector == nil || len(selector.MatchLabels) == 0 || len(selector.MatchExpressions) > 0 || !labels.SelectorFromSet(selector.MatchLabels).Matches(labels.Set(spec.Labels)) ||
		spec.Spec.HostNetwork || spec.Spec.ServiceAccountName != i.Account {
		return ReservedWorkload{}, nil
	}
	if (ref != nil || i.NamespaceType == "Platform") && (spec.Annotations["linkerd.io/inject"] != "enabled" || bypassesTransport(i.Namespace, i.Account, spec.Annotations)) {
		return ReservedWorkload{}, nil
	}
	sa, err := k.CoreV1().ServiceAccounts(i.Namespace).Get(ctx, i.Account, metav1.GetOptions{})
	if err != nil {
		return ReservedWorkload{}, absent(err, "", "serviceaccounts", i.Account)
	}
	if sa.UID == "" || sa.DeletionTimestamp != nil || i.AccountUID != "" && sa.UID != i.AccountUID {
		return ReservedWorkload{}, nil
	}
	i.WorkloadUID, i.AccountUID = id, sa.UID
	if i.InstallationUID == "" {
		i.InstallationUID = id
	}
	out.Template = spec
	out.Instance = i
	out.Selector = maps.Clone(selector.MatchLabels)
	return out, nil
}

// Source joins the cluster-scoped Application with the controller recorded
// by ApplicationReconciler. A Pod label cannot create an application.
func (r Registry) Source(ctx context.Context, ns string, uid types.UID, source map[string]string) (ReservedWorkload, error) {
	return r.ResolveSource(ctx, ns, uid, sourceSpec(source))
}

func sourceSpec(src map[string]string) SourceSpec {
	return SourceSpec{NamespaceType: src["namespaceType"], Namespace: src["namespace"], Application: src["application"], Account: src["serviceAccount"]}
}

func (r Registry) ResolveSource(ctx context.Context, ns string, uid types.UID, source SourceSpec) (ReservedWorkload, error) {
	var zero ReservedWorkload
	name, sa := source.Application, source.Account
	system := source.NamespaceType == "UserSpace"
	if name == "" || sa == "" || sa == "default" || uid == "" || (source.NamespaceType != "" && !system && source.NamespaceType != "Platform") ||
		(system && !strings.HasPrefix(ns, "user-space-")) ||
		(!system && ns != source.Namespace) {
		return zero, nil
	}
	if source.NamespaceType == "Platform" {
		return r.platformSource(ctx, ns, uid, source)
	}
	key := app.AppResourceName(name, ns)
	o, err := r.Dynamic.Resource(Applications).Get(ctx, key, metav1.GetOptions{})
	if MissingObject(err, Applications.Group, Applications.Resource, key) && system && (name == "wizard" && sa == "bfl-wizard" || name == "authelia" && sa == "bfl-login") {
		deploy, chart := name, name
		if name == "authelia" {
			deploy, chart = "authelia-deployment", "auth"
		}
		// Installer and UserController use different Helm release names.
		d, e := r.Client.AppsV1().Deployments(ns).Get(ctx, deploy, metav1.GetOptions{})
		if e != nil {
			return zero, absent(e, "apps", "deployments", deploy)
		}
		owner := strings.TrimPrefix(ns, "user-space-")
		release := d.Annotations["meta.helm.sh/release-name"]
		if owner == "" || d.UID == "" || d.DeletionTimestamp != nil || d.Labels["app.kubernetes.io/managed-by"] != "Helm" ||
			d.Annotations["meta.helm.sh/release-namespace"] != ns || (release != chart && release != chart+"-"+owner) ||
			d.Spec.Template.Labels["app"] != name || d.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
			return zero, nil
		}
		return r.workload(ctx, Instance{Namespace: ns, NamespaceUID: uid, NamespaceType: "UserSpace", Owner: owner, Application: name, Account: sa, InstallationUID: d.UID, WorkloadUID: d.UID}, deploy)
	}
	if MissingObject(err, Applications.Group, Applications.Resource, key) && system && name == "bfl" && sa == "bytetrade-controller" {
		// The launcher is installed before ApplicationReconciler. Only its
		// release-owned StatefulSet may serve as the pinned registration.
		owner := strings.TrimPrefix(ns, "user-space-")
		launcher, e := r.Client.AppsV1().StatefulSets(ns).Get(ctx, "bfl", metav1.GetOptions{})
		if e != nil {
			return zero, absent(e, "apps", "statefulsets", "bfl")
		}
		if !LauncherOwned(launcher.ObjectMeta, owner) || launcher.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
			return zero, nil
		}
		return r.workload(ctx, Instance{Namespace: ns, NamespaceUID: uid, NamespaceType: "UserSpace", Owner: owner, Application: name, Account: sa, InstallationUID: launcher.UID, WorkloadUID: launcher.UID}, name)
	}
	if err != nil {
		return zero, absent(err, Applications.Group, Applications.Resource, key)
	}
	owner := stringAt(o, "spec", "owner")
	isSystem, _, _ := unstructured.NestedBool(o.Object, "spec", "isSysApp")
	work := types.UID(o.GetAnnotations()[WorkloadKey])
	account := types.UID(o.GetAnnotations()[AccountKey])
	if account == "" || work == "" || o.GetUID() == "" || o.GetDeletionTimestamp() != nil || o.GetName() != key || stringAt(o, "spec", "namespace") != ns || stringAt(o, "spec", "name") != name || owner == "" ||
		(system && (!isSystem || ns != "user-space-"+owner)) ||
		(!system && (isSystem || sa == "default" || strings.HasPrefix(ns, "user-space-") || strings.HasPrefix(ns, "os-"))) {
		return zero, nil
	}
	i := Instance{Namespace: ns, NamespaceUID: uid, NamespaceType: source.NamespaceType, Owner: owner, InstallationUID: o.GetUID(), Application: name, Account: sa, AccountUID: account, WorkloadUID: work}
	return r.workload(ctx, i, stringAt(o, "spec", "deployment"))
}

// Receiver verifies the selected Service listener before publishing its UIDs.
func (r Registry) Receiver(ctx context.Context, set *unstructured.Unstructured, uid types.UID) (Receiver, error) {
	var zero Receiver
	v, err := Target(set)
	if err != nil {
		return Receiver{}, err
	}
	ns, name := v.Namespace, v.Service
	if uid == "" || ns == "" || name == "" {
		return zero, fmt.Errorf("missing receiver scope")
	}
	w, err := r.resolveWorkload(ctx, Instance{Namespace: ns, NamespaceUID: uid, Application: name, Owner: "platform", Account: v.Account}, name, v.Workload)
	if err != nil {
		return zero, err
	}
	if !w.Instance.complete() {
		return zero, fmt.Errorf("no dedicated receiver workload")
	}
	svc, err := r.Client.CoreV1().Services(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return zero, err
	}
	receiver := Receiver{Instance: w.Instance, Service: name, ServiceUID: svc.UID, Selector: w.Selector}
	if svc.UID == "" || svc.DeletionTimestamp != nil || svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.PublishNotReadyAddresses || len(svc.Spec.ExternalIPs) != 0 || !maps.Equal(receiver.serviceSelector(), svc.Spec.Selector) {
		return zero, fmt.Errorf("unbound service")
	}
	var found *core.ServicePort
	for j := range svc.Spec.Ports {
		p := &svc.Spec.Ports[j]
		if p.Name != v.PortName {
			continue
		}
		if found != nil || p.Protocol != core.ProtocolTCP || p.Port < 1 || p.Port > 65535 {
			return zero, fmt.Errorf("invalid service port")
		}
		found = p
	}
	if found == nil {
		return zero, fmt.Errorf("unverified service port")
	}
	target := found.TargetPort.IntVal
	if v.Workload != nil {
		if found.Port != v.Port || found.TargetPort != v.TargetPort {
			return zero, fmt.Errorf("service listener differs from declaration")
		}
		target, err = receiver.listenerPort(&w.Template.Spec, found.TargetPort)
		if err != nil {
			return zero, err
		}
	}
	// Check the resolved port so an alias or a named target cannot attach
	// an HTTP capability to the authenticated public key listener.
	if ns == "os-framework" && w.Instance.Account == AppServiceAccount && target == AppServiceJWKSPort {
		return zero, fmt.Errorf("reserved JWKS listener")
	}
	if target < 1 || target > 65535 || opaquePort(w.Template.Annotations["config.linkerd.io/opaque-ports"], target) {
		return zero, fmt.Errorf("invalid HTTP listener")
	}
	receiver.PortName, receiver.Port, receiver.TargetPort = found.Name, found.Port, target
	return receiver, nil
}

func (r Receiver) Pin() map[string]any {
	selector := map[string]any{}
	for k, v := range r.Selector {
		selector[k] = v
	}
	return map[string]any{"workloadUID": string(r.WorkloadUID), "accountUID": string(r.AccountUID), "serviceUID": string(r.ServiceUID), "namespaceUID": string(r.NamespaceUID), "port": int64(r.Port), "targetPort": int64(r.TargetPort), "selector": selector}
}

func PublishedReceiver(set *unstructured.Unstructured) (Receiver, error) {
	if !Current(set, "AppCapabilitySet") || !Published(set) {
		return Receiver{}, fmt.Errorf("unpublished set")
	}
	v, err := Target(set)
	if err != nil {
		return Receiver{}, err
	}
	pin, _, _ := unstructured.NestedMap(set.Object, "status", "publication", "receiver")
	id := func(k string) types.UID { s, _, _ := unstructured.NestedString(pin, k); return types.UID(s) }
	port, _, _ := unstructured.NestedInt64(pin, "port")
	target, _, _ := unstructured.NestedInt64(pin, "targetPort")
	if port < 1 || port > 65535 || target < 1 || target > 65535 {
		return Receiver{}, fmt.Errorf("invalid published port")
	}
	sel, _, _ := unstructured.NestedStringMap(pin, "selector")
	i := Instance{Namespace: v.Namespace, NamespaceUID: id("namespaceUID"), Application: v.Service, Owner: "platform", Account: v.Account, AccountUID: id("accountUID"), WorkloadUID: id("workloadUID"), InstallationUID: id("workloadUID")}
	r := Receiver{Instance: i, Service: v.Service, PortName: v.PortName, Port: int32(port), TargetPort: int32(target), ServiceUID: id("serviceUID"), Selector: sel}
	return r, r.registration(set)
}

// LauncherOwned validates the bootstrap identity in both discovery and
// the HTTP handler. Never accept a tenant supplied as an HTTP parameter.
func LauncherOwned(m metav1.ObjectMeta, owner string) bool {
	return owner != "" && m.Name == "bfl" && m.Namespace == "user-space-"+owner && m.UID != "" && m.DeletionTimestamp == nil &&
		m.Annotations["username"] == owner && m.Annotations["meta.helm.sh/release-namespace"] == m.Namespace && m.Annotations["meta.helm.sh/release-name"] == "launcher-"+owner
}
