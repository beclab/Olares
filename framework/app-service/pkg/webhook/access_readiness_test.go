package webhook

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	kt "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	clientfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func handoffMeta(ns, name string) meta.ObjectMeta {
	return meta.ObjectMeta{Namespace: ns, Name: name, UID: types.UID(name + "-uid"), Generation: 1}
}

func handoffEndpoints(b builtin) []runtime.Object {
	ns, name := b.namespace, b.deployment
	newMeta := func(name string) meta.ObjectMeta { return handoffMeta(ns, name) }
	parent := func(kind, name string) []meta.OwnerReference {
		return []meta.OwnerReference{{Kind: kind, Name: name, UID: newMeta(name).UID, Controller: ptr.To(true)}}
	}
	labels := map[string]string{"app": name}
	if name == "authelia-deployment" {
		labels["app"] = "authelia"
	}
	selector := &meta.LabelSelector{MatchLabels: labels}
	template := core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: labels, Annotations: map[string]string{"linkerd.io/inject": "enabled"}}, Spec: core.PodSpec{ServiceAccountName: b.account}}
	port := core.ServicePort{Name: b.service, Protocol: core.ProtocolTCP, Port: b.port, TargetPort: intstr.FromInt32(b.target)}
	service := &core.Service{ObjectMeta: newMeta(b.service), Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: maps.Clone(labels)}}
	switch b.service {
	case "wizard":
		service.Spec.Type = core.ServiceTypeNodePort
		port.NodePort = 30180
	case "authelia-backend":
		port.Name = "authelia"
	case "infisical-service":
		port.Name = "sidecar"
	case "vault-server":
		port.Name = "server"
		service.Spec.Ports = append(service.Spec.Ports, core.ServicePort{Name: "admin", Protocol: core.ProtocolTCP, Port: 3010, TargetPort: intstr.FromInt(3010)})
	case "app-service":
		port.Name = "api"
	case "integration-api":
		port.TargetPort = intstr.FromString("http")
		fallthrough
	case "files-desktop", "market-desktop":
		service.Spec.Selector["linkerd.io/control-plane-ns"] = "os-mesh"
	}
	service.Spec.Ports = append(service.Spec.Ports, port)
	pod := &core.Pod{ObjectMeta: newMeta(name + "-pod"), Spec: template.Spec, Status: core.PodStatus{Phase: core.PodRunning,
		PodIPs: []core.PodIP{{IP: "10.1.0.1"}}, Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}},
		InitContainerStatuses: []core.ContainerStatus{{Name: "linkerd-proxy", Ready: true}}}}
	pod.Labels = maps.Clone(labels)
	pod.Labels["linkerd.io/control-plane-ns"] = "os-mesh"
	endpoints := &discovery.EndpointSlice{ObjectMeta: newMeta(b.service + "-endpoints"),
		Ports: []discovery.EndpointPort{{Port: &b.target, Protocol: ptr.To(core.ProtocolTCP)}},
		Endpoints: []discovery.Endpoint{{Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}, Addresses: []string{"10.1.0.1"},
			TargetRef: &core.ObjectReference{Kind: "Pod", Name: pod.Name, Namespace: ns, UID: pod.UID}}}}
	endpoints.Labels = map[string]string{discovery.LabelServiceName: b.service}
	endpoints.OwnerReferences = parent("Service", b.service)
	objects := []runtime.Object{service, pod, endpoints, &core.ServiceAccount{ObjectMeta: newMeta(b.account)}}
	if name == "files" {
		pod.OwnerReferences = parent("DaemonSet", name)
		return append(objects, &apps.DaemonSet{ObjectMeta: newMeta(name), Spec: apps.DaemonSetSpec{Selector: selector, Template: template},
			Status: apps.DaemonSetStatus{ObservedGeneration: 1, DesiredNumberScheduled: 1, UpdatedNumberScheduled: 1, NumberReady: 1}})
	}
	d := &apps.Deployment{ObjectMeta: newMeta(name), Spec: apps.DeploymentSpec{Selector: selector, Template: template},
		Status: apps.DeploymentStatus{ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}
	d.Labels = map[string]string{"app.kubernetes.io/managed-by": "Helm"}
	d.Annotations = map[string]string{"meta.helm.sh/release-namespace": ns, "meta.helm.sh/release-name": name}
	if name == "authelia-deployment" {
		d.Annotations["meta.helm.sh/release-name"] = "auth"
	}
	rs := &apps.ReplicaSet{ObjectMeta: newMeta(name + "-rs")}
	rs.OwnerReferences = parent("Deployment", name)
	pod.OwnerReferences = parent("ReplicaSet", rs.Name)
	return append(objects, d, rs)
}

func TestMiddlewareHandoffRejectsStaleEndpoints(t *testing.T) {
	b := builtin{"os-platform", "tapr-middleware", "middleware-operator", "middleware-service", 80, 9080}
	for _, fault := range []string{"", "pod", "ip", "proxy", "owner", "port", "account", "rollout", "terminating"} {
		t.Run(fault, func(t *testing.T) {
			objects := handoffEndpoints(b)
			for _, o := range objects {
				switch v := o.(type) {
				case *apps.Deployment:
					if fault == "rollout" {
						v.Status.UpdatedReplicas = 0
					}
					if fault == "account" {
						v.Spec.Template.Spec.ServiceAccountName = "default"
					}
				case *core.Service:
					if fault == "port" {
						v.Spec.Ports[0].TargetPort = intstr.FromInt(1234)
					}
				case *core.Pod:
					if fault == "proxy" {
						v.Status.InitContainerStatuses[0].Ready = false
					}
				case *discovery.EndpointSlice:
					switch fault {
					case "pod":
						v.Endpoints[0].TargetRef.UID = "replaced"
					case "ip":
						v.Endpoints[0].Addresses = []string{"10.1.0.2"}
					case "owner":
						v.OwnerReferences = nil
					case "terminating":
						v.Endpoints[0].Conditions.Terminating = ptr.To(true)
					}
				}
			}
			ok, err := MiddlewareReady(t.Context(), clientfake.NewClientBuilder().WithRuntimeObjects(objects...).Build())
			if fault == "" {
				require.NoError(t, err)
			}
			require.Equal(t, fault == "", ok)
		})
	}
}

// Use the real embedded catalog and registration code. The Kubernetes fakes
// supply API-server UIDs, list versions and the separate mesh status updates.
func TestFirstTenantHandoff(t *testing.T) {
	ctx := t.Context()
	const space = "user-space-alice"
	control := &core.Namespace{ObjectMeta: handoffMeta("", access.Namespace)}
	control.Labels = map[string]string{access.ManagedKey: "true"}
	control.Annotations = map[string]string{access.NamespacesKey: `{"os-framework":"os-framework-uid/true","os-gateway":"os-gateway-uid/false","os-protected":"os-protected-uid/true","user-space-alice":"user-space-alice-uid/false"}`}
	objects := []runtime.Object{control}
	for _, name := range []string{access.Executor, access.Registrar} {
		objects = append(objects, &core.ServiceAccount{ObjectMeta: handoffMeta(access.Namespace, name)})
	}
	for name, kind := range map[string]string{space: security.UserSpace, "user-system-alice": security.Internal, "os-framework": "", "os-gateway": "", "os-protected": ""} {
		ns := &core.Namespace{ObjectMeta: handoffMeta("", name), Status: core.NamespaceStatus{Phase: core.NamespaceActive}}
		if kind != "" {
			ns.Labels = map[string]string{security.NamespaceOwnerLabel: "alice", security.TenantUID: "alice-uid", security.NamespaceTypeLabel: kind}
		}
		objects = append(objects, ns)
	}
	bfl := &apps.StatefulSet{ObjectMeta: handoffMeta(space, "bfl"), Status: apps.StatefulSetStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}
	bfl.Annotations = map[string]string{"username": "alice", "meta.helm.sh/release-name": "launcher-alice", "meta.helm.sh/release-namespace": space}
	bfl.Spec.Selector = &meta.LabelSelector{MatchLabels: map[string]string{"app": "bfl"}}
	bfl.Spec.Template.Labels = bfl.Spec.Selector.MatchLabels
	bfl.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
	bfl.Spec.Template.Spec.ServiceAccountName = "bytetrade-controller"
	objects = append(objects, bfl, &core.ServiceAccount{ObjectMeta: handoffMeta(space, "bytetrade-controller")})
	services := append(builtinServices("alice"),
		builtin{space, "wizard", "bfl-wizard", "wizard", 80, 80},
		builtin{"os-framework", "app-service", "app-service-runtime", "app-service", 6755, 6755},
		builtin{"os-framework", "system-provider", "provider-sa", "auth-provider-svc", 28080, 28080},
		builtin{"os-framework", "tapr-sysevent", "tapr-sysevent", "sys-event-svc", 80, 8080},
		builtin{"os-gateway", "gateway", "app-gateway-proxy", "gateway-service", 80, 80})
	for _, b := range services {
		objects = append(objects, handoffEndpoints(b)...)
	}
	market := &core.Service{ObjectMeta: handoffMeta("os-framework", "appstore-service"), Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": "market-deployment"},
		Ports: []core.ServicePort{{Name: "appstore-backend", Port: 81, Protocol: core.ProtocolTCP, TargetPort: intstr.FromInt(8080)}, {Name: "chart-repo", Port: 82, Protocol: core.ProtocolTCP, TargetPort: intstr.FromInt(82)}}}}
	objects = append(objects, market)
	k := fake.NewClientset(objects...)
	deploy, err := k.AppsV1().Deployments("os-gateway").Get(ctx, "gateway", meta.GetOptions{})
	require.NoError(t, err)
	k.PrependReactor("list", "deployments", func(a kt.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() != "os-gateway" {
			return false, nil, nil
		}
		deploy.Labels = map[string]string{"gateway.envoyproxy.io/owning-gateway-name": "app-gateway", "gateway.envoyproxy.io/owning-gateway-namespace": "os-gateway", "app.kubernetes.io/managed-by": "envoy-gateway", "app.kubernetes.io/component": "proxy"}
		return true, &apps.DeploymentList{ListMeta: meta.ListMeta{ResourceVersion: "1"}, Items: []apps.Deployment{*deploy}}, nil
	})
	gv := schema.GroupVersion{Group: access.Group, Version: access.Version}
	dc := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gv.WithResource("appcapabilitysets"): "AppCapabilitySetList", gv.WithResource("appaccesspolicies"): "AppAccessPolicyList", gv.WithResource("appaccessrequests"): "AppAccessRequestList"})
	dc.PrependReactor("list", "*", func(a kt.Action) (bool, runtime.Object, error) {
		gvr := a.GetResource()
		kind := map[string]string{"appcapabilitysets": "AppCapabilitySet", "appaccesspolicies": "AppAccessPolicy", "appaccessrequests": "AppAccessRequest"}[gvr.Resource]
		obj, err := dc.Tracker().List(gvr, gv.WithKind(kind), access.Namespace)
		require.NoError(t, err)
		obj.(meta.ListInterface).SetResourceVersion("1")
		return true, obj, nil
	})
	dc.PrependReactor("create", "*", func(a kt.Action) (bool, runtime.Object, error) {
		o := a.(kt.CreateAction).GetObject().(*unstructured.Unstructured)
		o.SetUID(types.UID(o.GetName() + "-uid"))
		o.SetGeneration(1)
		return false, nil, nil
	})
	desktop := new(unstructured.Unstructured)
	desktop.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	desktop.SetName(app.AppResourceName("olares-app", space))
	desktop.SetAnnotations(map[string]string{access.WorkloadKey: "olares-app-deployment-uid", access.AccountKey: "system-frontend-uid"})
	desktop.Object["spec"] = map[string]any{"namespace": space, "name": "olares-app", "owner": "alice", "deployment": "olares-app-deployment", "isSysApp": true}
	_, err = dc.Resource(access.Applications).Create(ctx, desktop, meta.CreateOptions{})
	require.NoError(t, err)
	r := access.Registry{Client: k, Dynamic: dc}
	a, scope, err := r.Platform(ctx, control.UID)
	require.NoError(t, err)
	guard, err := a.Registration([]byte("ca"), control.UID, scope)
	require.NoError(t, err)
	configs := k.AdmissionregistrationV1().ValidatingWebhookConfigurations()
	_, err = configs.Create(ctx, guard, meta.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, r.RecordBuiltins(ctx, control.UID, "rev"))
	w := access.SystemGrantReconciler{Registry: r, Installation: control.UID, Executor: access.Executor + "-uid"}
	_, err = w.Reconcile(ctx, reconcile.Request{})
	require.NoError(t, err)
	require.NoError(t, r.RecordBuiltins(ctx, control.UID, "rev"))
	a, err = r.Guarded(ctx, control.UID)
	require.NoError(t, err)
	catalog, err := r.Catalog(ctx)
	require.NoError(t, err)
	require.Len(t, catalog.Policies, 26)
	require.NoError(t, r.Bind(ctx, a, catalog))
	guard, err = configs.Get(ctx, access.GuardName, meta.GetOptions{})
	require.NoError(t, err)
	request := "rev/nonce/" + time.Now().Add(time.Minute).UTC().Format(time.RFC3339) + "/install/alice/alice-uid"
	cm := &core.ConfigMap{ObjectMeta: handoffMeta(access.Namespace, "traffic-policy-status")}
	cm.Annotations = map[string]string{"revision": "rev", access.Group + "/network-installation": string(control.UID), access.Group + "/handoff-request": request, access.Group + "/helm-complete": "rev"}
	user := &iam.User{ObjectMeta: handoffMeta("", "alice")}
	s := runtime.NewScheme()
	require.NoError(t, scheme.AddToScheme(s))
	require.NoError(t, iam.AddToScheme(s))
	c := clientfake.NewClientBuilder().WithScheme(s).WithRuntimeObjects(objects...).WithObjects(cm, guard, user).Build()
	check := func() error { return checkHandoff(ctx, c, r, control.UID, "rev") }
	require.ErrorContains(t, check(), "waiting for current tenant grant")
	require.ErrorContains(t, tenantHandoff(ctx, c, r, a, "rev", "alice", "bob-uid", false), "tenant changed")
	policies := dc.Resource(gv.WithResource("appaccesspolicies")).Namespace(access.Namespace)
	var wizard *unstructured.Unstructured
	for _, p := range catalog.Policies {
		source, _, err := unstructured.NestedStringMap(p.Object, "spec", "system", "source")
		require.NoError(t, err)
		ns := source["namespace"]
		if ns == "" {
			ns = space
		}
		live, err := r.Source(ctx, ns, a.Fences[ns].UID, source)
		require.NoError(t, err)
		require.NotEmpty(t, live.Instance.AccountUID, p.GetName())
		status := p.Object["status"].(map[string]any)
		status["phase"] = "Applied"
		status["validUntil"] = time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
		status["observedGeneration"] = p.GetGeneration()
		status["matchedInstances"] = int64(1)
		status["identities"] = map[string]any{ns: live.Instance.Digest()}
		if p.GetName() == "wizard-vault" {
			wizard = p
			continue
		}
		_, err = policies.UpdateStatus(ctx, p, meta.UpdateOptions{})
		require.NoError(t, err)
	}
	require.NotNil(t, wizard)
	require.ErrorContains(t, check(), "wizard-vault")
	stale := wizard.DeepCopy()
	require.NoError(t, unstructured.SetNestedStringMap(stale.Object, map[string]string{"user-space-bob": "other"}, "status", "identities"))
	_, err = policies.UpdateStatus(ctx, stale, meta.UpdateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, check(), "wizard-vault")
	for field, value := range map[string]any{
		"observedGeneration": int64(0),
		"matchedInstances":   int64(2),
		"validUntil":         time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
	} {
		stale = wizard.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(stale.Object, value, "status", field))
		_, err = policies.UpdateStatus(ctx, stale, meta.UpdateOptions{})
		require.NoError(t, err)
		require.ErrorContains(t, check(), "wizard-vault", field)
	}
	// Only upgrade may accept a completed wizard without a live binding.
	blocked := wizard.DeepCopy()
	status := blocked.Object["status"].(map[string]any)
	status["phase"], status["reason"], status["matchedInstances"] = "Blocked", "NoVerifiedBinding", int64(0)
	delete(status, "validUntil")
	delete(status, "identities")
	_, err = policies.UpdateStatus(ctx, blocked, meta.UpdateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, tenantHandoff(ctx, c, r, a, "rev", "alice", user.UID, true), "wizard-vault")
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: "alice"}, user))
	user.Annotations = map[string]string{"bytetrade.io/wizard-status": "completed"}
	require.NoError(t, c.Update(ctx, user))
	require.NoError(t, tenantHandoff(ctx, c, r, a, "rev", "alice", user.UID, true))
	require.ErrorContains(t, check(), "wizard-vault")
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: access.GuardName}, guard))
	require.Empty(t, guard.Annotations[access.Group+"/handoff-ready"])
	_, err = policies.UpdateStatus(ctx, wizard, meta.UpdateOptions{})
	require.NoError(t, err)
	require.NoError(t, check())
	var answer admission.ValidatingWebhookConfiguration
	require.NoError(t, c.Get(ctx, client.ObjectKey{Name: access.GuardName}, &answer))
	require.Contains(t, answer.Annotations[access.Group+"/handoff-ready"], fmt.Sprintf("%x/", sha256.Sum256([]byte(request))))
	require.NoError(t, unstructured.SetNestedField(wizard.Object, "Revoked", "spec", "desiredState"))
	_, err = policies.Update(ctx, wizard, meta.UpdateOptions{})
	require.NoError(t, err)
	require.ErrorContains(t, tenantHandoff(ctx, c, r, a, "rev", "alice", "alice-uid", false), "wizard-vault")
}
