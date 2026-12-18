//go:build accessenvtest

package projection

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	reg "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	rbac "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

const desktopYAML = `apiVersion: access.olares.io/v1alpha2
kind: AppCapabilitySet
metadata: {name: app-service-api-v1, namespace: os-app-access}
spec:
  target: {namespace: os-framework, service: app-service, portName: api, serviceAccount: app-service-runtime}
  capabilities:
    - name: read-system-envs
      method: GET
      path: /app-service/v1/systemenvs
      allowedSources:
        - {type: SystemApp, application: olares-app, serviceAccount: system-frontend}
---
apiVersion: access.olares.io/v1alpha2
kind: AppAccessPolicy
metadata: {name: desktop-read-system-envs, namespace: os-app-access}
spec:
  system:
    source: {namespaceType: UserSpace, application: olares-app, serviceAccount: system-frontend}
    targetRef: app-service-api-v1
    capabilities: [read-system-envs]
  desiredState: Active
`

// A real API server stores, defaults and re-reads both layers. The test
// supplies controller-owned Pods and status because envtest has no kubelet.
func TestNativeDesktopPublication(t *testing.T) {
	paths, err := filepath.Glob("../../../.olares/config/cluster/crds/*.access.olares.io.yaml")
	require.NoError(t, err)
	paths = append(paths, "../../../.olares/config/cluster/crds/app.bytetrade.io_applications.yaml")
	for _, gvr := range meshResources {
		paths = append(paths, "../../../../app-gateway/.olares/config/cluster/crds/"+gvr.Resource+"."+gvr.Group+".yaml")
	}
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true, CRDDirectoryPaths: paths}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	cfg.QPS, cfg.Burst = 200, 300
	dc, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	k, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	r := access.Registry{Client: k, Dynamic: dc}
	ctx := t.Context()
	create := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	meta := func(ns, name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: ns} }
	ns := func(name string) *core.Namespace {
		o, err := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta("", name)}, create)
		require.NoError(t, err)
		return o
	}
	src, dst, control := ns("user-space-alice"), ns("os-framework"), ns(access.Namespace)
	for _, n := range []*core.Namespace{src, dst} {
		transport := meshIngress(n.Name)
		transport.Labels = map[string]string{"app.kubernetes.io/managed-by": access.Executor, "access.olares.io/network-uid": string(n.UID)}
		transport.Annotations = map[string]string{"access.olares.io/network-installation": string(control.UID)}
		_, err = k.NetworkingV1().NetworkPolicies(n.Name).Create(ctx, &transport, create)
		require.NoError(t, err)
	}
	control.Annotations = map[string]string{access.NamespacesKey: fmt.Sprintf("{%q:%q,%q:%q}", src.Name, string(src.UID)+"/false", dst.Name, string(dst.UID)+"/true")}
	_, err = k.CoreV1().Namespaces().Update(ctx, control, metav1.UpdateOptions{})
	require.NoError(t, err)
	f, _, err := access.Scope(control, control.UID)
	require.NoError(t, err)
	a := access.Authority{Fences: f}
	template := func(ns, account, key, name string) core.PodTemplateSpec {
		_, err := k.CoreV1().ServiceAccounts(ns).Create(ctx, &core.ServiceAccount{ObjectMeta: meta(ns, account)}, create)
		require.NoError(t, err)
		return core.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{key: name}}, Spec: core.PodSpec{ServiceAccountName: account, Containers: []core.Container{{Name: "api", Image: "example.invalid/test", Ports: []core.ContainerPort{{Name: "api", ContainerPort: 6755}}}}}}
	}
	front := template(src.Name, "system-frontend", "app", "olares-app")
	back := template(dst.Name, "app-service-runtime", "tier", "app-service")
	back.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
	selector := func(p core.PodTemplateSpec) *metav1.LabelSelector {
		return &metav1.LabelSelector{MatchLabels: p.Labels}
	}
	owner := func(kind, name string, id types.UID) []metav1.OwnerReference {
		return []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: kind, Name: name, UID: id, Controller: ptr.To(true)}}
	}
	dep, err := k.AppsV1().Deployments(src.Name).Create(ctx, &apps.Deployment{ObjectMeta: meta(src.Name, "olares-app-deployment"), Spec: apps.DeploymentSpec{Selector: selector(front), Template: front}}, create)
	require.NoError(t, err)
	rs := &apps.ReplicaSet{ObjectMeta: meta(src.Name, "front"), Spec: apps.ReplicaSetSpec{Selector: selector(front), Template: front}}
	rs.OwnerReferences = owner("Deployment", dep.Name, dep.UID)
	rs, err = k.AppsV1().ReplicaSets(src.Name).Create(ctx, rs, create)
	require.NoError(t, err)
	sts, err := k.AppsV1().StatefulSets(dst.Name).Create(ctx, &apps.StatefulSet{ObjectMeta: meta(dst.Name, "app-service"), Spec: apps.StatefulSetSpec{Selector: selector(back), Template: back, ServiceName: "app-service"}}, create)
	require.NoError(t, err)
	svc, err := k.CoreV1().Services(dst.Name).Create(ctx, &core.Service{ObjectMeta: meta(dst.Name, "app-service"), Spec: core.ServiceSpec{Selector: back.Labels, Ports: []core.ServicePort{{Name: "api", Port: 6755, TargetPort: intstr.FromInt(6755)}}}}, create)
	require.NoError(t, err)
	pod := func(ns string, tmp core.PodTemplateSpec, refs []metav1.OwnerReference, ip string) *core.Pod {
		p := &core.Pod{ObjectMeta: meta(ns, tmp.Spec.ServiceAccountName), Spec: tmp.Spec}
		p.Labels = meshed(tmp.Labels).MatchLabels
		p.Annotations = map[string]string{"linkerd.io/proxy-version": "stable"}
		p.OwnerReferences = refs
		p.Spec.Containers = append(p.Spec.Containers, core.Container{Name: "linkerd-proxy", Image: "example.invalid/proxy", Ports: []core.ContainerPort{{ContainerPort: 4143}}})
		pods := k.CoreV1().Pods(ns)
		p, err := pods.Create(ctx, p, create)
		require.NoError(t, err)
		p.Status = core.PodStatus{Phase: core.PodRunning, PodIP: ip, PodIPs: []core.PodIP{{IP: ip}}, Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}, ContainerStatuses: []core.ContainerStatus{{Name: "linkerd-proxy", Ready: true, ContainerID: "containerd://test", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}
		p, err = pods.UpdateStatus(ctx, p, metav1.UpdateOptions{})
		require.NoError(t, err)
		return p
	}
	pod(src.Name, front, owner("ReplicaSet", rs.Name, rs.UID), "10.1.1.1")
	target := pod(dst.Name, back, owner("StatefulSet", sts.Name, sts.UID), "10.1.1.2")
	sl := &discovery.EndpointSlice{ObjectMeta: meta(dst.Name, "api"), AddressType: discovery.AddressTypeIPv4, Ports: []discovery.EndpointPort{{Name: ptr.To("api"), Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(int32(6755))}}, Endpoints: []discovery.Endpoint{{Addresses: []string{target.Status.PodIP}, Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}, TargetRef: &core.ObjectReference{Kind: "Pod", Name: target.Name, Namespace: dst.Name, UID: target.UID}}}}
	sl.OwnerReferences = owner("Service", svc.Name, svc.UID)
	sl.OwnerReferences[0].APIVersion = "v1"
	sl.Labels = map[string]string{discovery.LabelServiceName: svc.Name}
	_, err = k.DiscoveryV1().EndpointSlices(dst.Name).Create(ctx, sl, create)
	require.NoError(t, err)
	dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(desktopYAML), 4096)
	for _, resource := range []string{"appcapabilitysets", "appaccesspolicies"} {
		var obj unstructured.Unstructured
		require.NoError(t, dec.Decode(&obj))
		res := dc.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: resource}).Namespace(access.Namespace)
		_, err = res.Apply(ctx, obj.GetName(), &obj, metav1.ApplyOptions{FieldManager: "kubectl"})
		require.NoError(t, err)
	}
	converge := func(phase string, want int) {
		t.Helper()
		for range 18 {
			i, err := discover(ctx, r, a, control.UID, time.Now())
			require.NoError(t, err)
			done, err := i.Step(ctx, r, time.Now())
			require.NoError(t, err)
			if !done {
				continue
			}
			policy, err := r.Read(ctx, "appaccesspolicies", "desktop-read-system-envs")
			require.NoError(t, err)
			got, _, _ := unstructured.NestedString(policy.Object, "status", "phase")
			require.Equal(t, phase, got)
			for kind, gvr := range meshResources {
				list, err := dc.Resource(gvr).Namespace(dst.Name).List(ctx, metav1.ListOptions{})
				require.NoError(t, err)
				switch kind {
				case "Server":
					require.Len(t, list.Items, 1)
				case "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy":
					require.Len(t, list.Items, want)
				default:
					require.Empty(t, list.Items)
				}
			}
			np, err := k.NetworkingV1().NetworkPolicies(dst.Name).Get(ctx, "mesh-inbound", metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, meshIngress(dst.Name).Spec, np.Spec)
			return
		}
		t.Fatal("projection did not converge")
	}
	converge("Blocked", 0)
	sourceSA, err := k.CoreV1().ServiceAccounts(src.Name).Get(ctx, "system-frontend", metav1.GetOptions{})
	require.NoError(t, err)
	application := &unstructured.Unstructured{Object: object{"spec": object{"name": "olares-app", "appid": "olares-app", "isSysApp": true, "namespace": src.Name, "owner": "alice", "deployment": dep.Name}}}
	application.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	application.SetName(app.AppResourceName("olares-app", src.Name))
	application.SetAnnotations(map[string]string{access.AccountKey: string(sourceSA.UID), access.WorkloadKey: string(dep.UID)})
	api := dc.Resource(access.Applications)
	application, err = api.Create(ctx, application, create)
	require.NoError(t, err)
	converge("Applied", 1)
	t.Run("watch caller readiness and revoke before the next audit", func(t *testing.T) {
		network := Handoff{Name: dst.Name, UID: dst.UID, Exclusive: true}
		i := Installation{Network: []Handoff{network, {Name: src.Name, UID: src.UID, Exclusive: true}}, Mesh: []MeshHandoff{{Handoff: network}}}
		limited := executorConfig(t, ctx, k, cfg, &i)
		// Match the controller entrypoint, independently of the test driver.
		limited.QPS, limited.Burst = 60, 120
		_, err := k.CoreV1().ServiceAccounts(access.Namespace).Create(ctx, &core.ServiceAccount{ObjectMeta: meta(access.Namespace, access.Registrar)}, create)
		require.NoError(t, err)
		for _, role := range access.WriterRoles() {
			if role.Name != access.Executor {
				continue
			}
			_, err = k.RbacV1().Roles(access.Namespace).Create(ctx, &role, create)
			require.NoError(t, err)
			_, err = k.RbacV1().RoleBindings(access.Namespace).Create(ctx, &rbac.RoleBinding{ObjectMeta: role.ObjectMeta, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "Role", Name: role.Name}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: access.Namespace, Name: role.Name}}}, create)
			require.NoError(t, err)
		}
		authority, digest, err := r.Platform(ctx, control.UID)
		require.NoError(t, err)
		// Pin the controller scope. Admission itself is covered by the
		// separate TLS webhook test, not by this non-matching registration.
		hook := reg.ValidatingWebhook{Name: "objects.access.olares.io", ClientConfig: reg.WebhookClientConfig{URL: ptr.To("https://127.0.0.1:1/")}, SideEffects: ptr.To(reg.SideEffectClassNone), AdmissionReviewVersions: []string{"v1"}}
		_, err = k.AdmissionregistrationV1().ValidatingWebhookConfigurations().Create(ctx, &reg.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: access.GuardName, Annotations: authority.Pins(control.UID, digest)}, Webhooks: []reg.ValidatingWebhook{hook}}, create)
		require.NoError(t, err)
		run, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			done <- runManager(run, limited, control.UID, authority.Writers[access.Executor], "indexed-desktop")
		}()
		defer func() {
			stop()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(8 * time.Second):
				t.Error("controller did not stop")
			}
		}()
		pods := k.CoreV1().Pods(src.Name)
		auth := dc.Resource(meshResources["AuthorizationPolicy"]).Namespace(dst.Name)
		services := k.CoreV1().Services(src.Name)
		noise, err := services.Create(ctx, &core.Service{ObjectMeta: meta(src.Name, "unrelated"), Spec: core.ServiceSpec{Ports: []core.ServicePort{{Port: 8080}}}}, create)
		require.NoError(t, err)
		defer func() { require.NoError(t, services.Delete(ctx, noise.Name, metav1.DeleteOptions{})) }()
		var times []time.Duration
		for n := range 32 {
			for _, ready := range []bool{false, true} {
				live, err := pods.Get(ctx, "system-frontend", metav1.GetOptions{})
				require.NoError(t, err)
				live.Status.ContainerStatuses[0].Ready = ready
				start := time.Now()
				_, err = pods.UpdateStatus(ctx, live, metav1.UpdateOptions{})
				require.NoError(t, err)
				// Interleave four unrelated watched changes per transition.
				for j := range 4 {
					noise.Annotations = map[string]string{"iteration": fmt.Sprintf("%d-%t-%d", n, ready, j)}
					updated, err := services.Update(ctx, noise, metav1.UpdateOptions{})
					require.NoError(t, err)
					noise = updated
				}
				require.Eventually(t, func() bool {
					list, e := auth.List(ctx, metav1.ListOptions{})
					return e == nil && ((!ready && len(list.Items) == 0) || (ready && len(list.Items) == 1))
				}, 6*time.Second, 15*time.Millisecond, "caller ready=%t cycle=%d", ready, n)
				if !ready {
					times = append(times, time.Since(start))
				}
			}
		}
		slices.Sort(times)
		t.Logf("watch revocations n=%d median=%s p95=%s max=%s, observed at API storage", len(times), (times[len(times)/2-1]+times[len(times)/2])/2, times[(95*len(times)+99)/100-1], times[len(times)-1])
	})
	converge("Applied", 1)
	t.Run("a conflicting stored alias withdraws the grant until removed", func(t *testing.T) {
		// Model an inconsistent persisted catalog independently of admission.
		set, err := r.Read(ctx, "appcapabilitysets", "app-service-api-v1")
		require.NoError(t, err)
		receiver, err := access.PublishedReceiver(set)
		require.NoError(t, err)
		alias := &unstructured.Unstructured{Object: object{"spec": set.DeepCopy().Object["spec"]}}
		alias.SetGroupVersionKind(set.GroupVersionKind())
		alias.SetName("other-catalog")
		alias.SetNamespace(access.Namespace)
		require.NoError(t, unstructured.SetNestedSlice(alias.Object, []any{object{
			"name": "all", "method": "GET", "pathType": "PathPrefix", "path": "/app-service/v1",
		}}, "spec", "capabilities"))
		sets := dc.Resource(set.GroupVersionKind().GroupVersion().WithResource("appcapabilitysets")).Namespace(access.Namespace)
		alias, err = sets.Create(ctx, alias, create)
		require.NoError(t, err)
		converge("Applied", 1)
		alias.Object["status"] = object{"publication": object{"uid": string(alias.GetUID()), "receiver": receiver.Pin()}}
		_, err = sets.UpdateStatus(ctx, alias, metav1.UpdateOptions{})
		require.NoError(t, err)
		converge("Blocked", 0)
		require.NoError(t, sets.Delete(ctx, alias.GetName(), metav1.DeleteOptions{}))
		converge("Applied", 1)
	})
	require.NoError(t, unstructured.SetNestedField(application.Object, false, "spec", "isSysApp"))
	application, err = api.Update(ctx, application, metav1.UpdateOptions{})
	require.NoError(t, err)
	converge("Blocked", 0)
	require.NoError(t, unstructured.SetNestedField(application.Object, true, "spec", "isSysApp"))
	application, err = api.Update(ctx, application, metav1.UpdateOptions{})
	require.NoError(t, err)
	converge("Applied", 1)
	application.SetAnnotations(map[string]string{access.AccountKey: string(sourceSA.UID), access.WorkloadKey: "replaced"})
	application, err = api.Update(ctx, application, metav1.UpdateOptions{})
	require.NoError(t, err)
	converge("Blocked", 0)
	application.SetAnnotations(map[string]string{access.AccountKey: string(sourceSA.UID), access.WorkloadKey: string(dep.UID)})
	_, err = api.Update(ctx, application, metav1.UpdateOptions{})
	require.NoError(t, err)
	converge("Applied", 1)
	policy, err := r.Read(ctx, "appaccesspolicies", "desktop-read-system-envs")
	require.NoError(t, err)
	require.NoError(t, unstructured.SetNestedField(policy.Object, "Revoked", "spec", "desiredState"))
	_, err = dc.Resource(policy.GroupVersionKind().GroupVersion().WithResource("appaccesspolicies")).Namespace(access.Namespace).Update(ctx, policy, metav1.UpdateOptions{})
	require.NoError(t, err)
	converge("Revoked", 0)

	t.Run("platform publication and tenant withdrawal", func(t *testing.T) {
		backend := func(name, app, account, ip string, ports ...core.ServicePort) {
			tmp := template(dst.Name, account, "app", app)
			tmp.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
			tmp.Spec.Containers[0].Ports = nil
			for _, port := range ports {
				tmp.Spec.Containers[0].Ports = append(tmp.Spec.Containers[0].Ports, core.ContainerPort{ContainerPort: port.TargetPort.IntVal})
			}
			d, err := k.AppsV1().Deployments(dst.Name).Create(ctx, &apps.Deployment{ObjectMeta: meta(dst.Name, name), Spec: apps.DeploymentSpec{Selector: selector(tmp), Template: tmp}}, create)
			require.NoError(t, err)
			rs := &apps.ReplicaSet{ObjectMeta: meta(dst.Name, name), Spec: apps.ReplicaSetSpec{Selector: selector(tmp), Template: tmp}}
			rs.OwnerReferences = owner("Deployment", d.Name, d.UID)
			rs, err = k.AppsV1().ReplicaSets(dst.Name).Create(ctx, rs, create)
			require.NoError(t, err)
			p := pod(dst.Name, tmp, owner("ReplicaSet", rs.Name, rs.UID), ip)
			if len(ports) == 0 {
				return
			}
			if name == "market-deployment" {
				name = "appstore-service"
			}
			svc, err := k.CoreV1().Services(dst.Name).Create(ctx, &core.Service{ObjectMeta: meta(dst.Name, name), Spec: core.ServiceSpec{Selector: tmp.Labels, Ports: ports}}, create)
			require.NoError(t, err)
			ep := sl.DeepCopy()
			ep.ObjectMeta = meta(dst.Name, name)
			ep.Labels = map[string]string{discovery.LabelServiceName: name}
			ep.OwnerReferences = owner("Service", name, svc.UID)
			ep.OwnerReferences[0].APIVersion = "v1"
			ep.Endpoints[0].Addresses = []string{ip}
			ep.Endpoints[0].TargetRef = &core.ObjectReference{Kind: "Pod", Name: p.Name, Namespace: dst.Name, UID: p.UID}
			ep.Ports = nil
			for _, port := range svc.Spec.Ports {
				ep.Ports = append(ep.Ports, discovery.EndpointPort{Name: ptr.To(port.Name), Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(port.TargetPort.IntVal)})
			}
			_, err = k.DiscoveryV1().EndpointSlices(dst.Name).Create(ctx, ep, create)
			require.NoError(t, err)
		}
		backend("vault-server", "vault-server", "bfl-vault", "10.1.1.3")
		backend("authelia-backend", "authelia-backend", "authelia-backend", "10.1.1.4", core.ServicePort{Name: "authelia", Port: 9091, TargetPort: intstr.FromInt(9091)})
		backend("market-deployment", "appstore", "market-sa", "10.1.1.5", core.ServicePort{Name: "appstore-backend", Port: 81, TargetPort: intstr.FromInt(8080)}, core.ServicePort{Name: "chart-repo", Port: 82, TargetPort: intstr.FromInt(82)})
		for _, file := range []string{"auth-access", "market-api", "market-charts", "application-api"} {
			contents, err := os.ReadFile("../../../../../cli/pkg/systemaccess/" + file + ".yaml")
			require.NoError(t, err)
			dec := yaml.NewYAMLOrJSONDecoder(strings.NewReader(string(contents)), 4096)
			for {
				o := new(unstructured.Unstructured)
				err := dec.Decode(o)
				if err == io.EOF {
					break
				}
				require.NoError(t, err)
				plural := "appcapabilitysets"
				if o.GetKind() == "AppAccessPolicy" {
					plural = "appaccesspolicies"
					switch o.GetName() {
					case "vault-auth-access", "desktop-market-api", "installer-market-charts", "market-application-api":
					default:
						continue
					}
				}
				res := dc.Resource(o.GroupVersionKind().GroupVersion().WithResource(plural)).Namespace(access.Namespace)
				_, err = res.Create(ctx, o, create)
				require.NoError(t, err)
			}
		}
		sync := func() {
			t.Helper()
			for range 64 {
				i, err := discover(ctx, r, a, control.UID, time.Now())
				require.NoError(t, err)
				require.NoError(t, i.bindingErr)
				done, err := i.Step(ctx, r, time.Now())
				require.NoError(t, err)
				if done {
					return
				}
			}
			t.Fatal("platform projections failed to converge")
		}
		phase := func(policy, want string) {
			t.Helper()
			p, err := r.Read(ctx, "appaccesspolicies", policy)
			require.NoError(t, err)
			got, _, _ := unstructured.NestedString(p.Object, "status", "phase")
			require.Equal(t, want, got, policy)
		}
		sync()
		for _, policy := range []string{"vault-auth-access", "desktop-market-api", "installer-market-charts", "market-application-api"} {
			phase(policy, "Applied")
		}
		delete(a.Fences, src.Name)
		sync()
		phase("desktop-market-api", "Blocked")
		phase("vault-auth-access", "Applied")
		routes, err := dc.Resource(meshResources["HTTPRoute"]).Namespace(dst.Name).List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		for _, route := range routes.Items {
			require.Empty(t, route.GetAnnotations()[tenantAnnotation])
		}
		accounts := k.CoreV1().ServiceAccounts(dst.Name)
		require.NoError(t, accounts.Delete(ctx, "bfl-vault", metav1.DeleteOptions{}))
		_, err = accounts.Create(ctx, &core.ServiceAccount{ObjectMeta: meta(dst.Name, "bfl-vault")}, create)
		require.NoError(t, err)
		sync()
		phase("vault-auth-access", "Blocked")
		phase("installer-market-charts", "Applied")
	})
}
