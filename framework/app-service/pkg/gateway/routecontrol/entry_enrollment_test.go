package routecontrol

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestAutomaticSystemEntry(t *testing.T) {
	ctx := t.Context()
	scheme := testScheme(t)
	require.NoError(t, iam.AddToScheme(scheme))
	require.NoError(t, apps.AddToScheme(scheme))
	now := time.Now().UTC()
	ctl := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: access.Namespace, UID: "installation"}}
	image := "beclab/l4-bfl-proxy@sha256:" + strings.Repeat("a", 64)
	release := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "olares-entry-release", Namespace: authNamespace, UID: "config", Annotations: map[string]string{access.InstallationKey: "installation", "meta.helm.sh/release-namespace": authNamespace, "meta.helm.sh/release-name": authNamespace}}, Data: map[string]string{"proxyImage": image}}
	sa := &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: authNamespace, Name: "app-service-runtime", UID: "writer"}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(gatewayObjects()...).WithObjects(ctl, release, sa).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			if o.GetUID() == "" {
				o.SetUID(types.UID(o.GetNamespace() + "-" + o.GetName()))
			}
			if o.GetGeneration() == 0 {
				o.SetGeneration(1)
			}
			return c.Create(ctx, o, opts...)
		},
	}).Build()
	create := func(o client.Object) { t.Helper(); require.NoError(t, c.Create(ctx, o)) }
	receiver := func(ns, name, app, sa string) {
		create(&apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: name, Labels: map[string]string{"applications.app.bytetrade.io/owner": strings.TrimPrefix(ns, "user-space-"), "applications.app.bytetrade.io/name": app}}, Spec: apps.DeploymentSpec{Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Annotations: map[string]string{"linkerd.io/inject": "enabled"}, Labels: map[string]string{"app": app}}, Spec: core.PodSpec{ServiceAccountName: sa}}}})
	}
	service := func(ns, name, app string, pairs ...int32) {
		svc := &core.Service{ObjectMeta: meta.ObjectMeta{Namespace: ns, Name: name}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: map[string]string{"app": app}}}
		for i := 0; i < len(pairs); i += 2 {
			svc.Spec.Ports = append(svc.Spec.Ports, core.ServicePort{Port: pairs[i], TargetPort: intstr.FromInt32(pairs[i+1]), Protocol: core.ProtocolTCP})
		}
		if name == marketBackend || name == "settings-secrets" || name == "settings-vault" {
			svc.Spec.Selector["linkerd.io/control-plane-ns"] = "os-mesh"
		}
		create(svc)
	}
	receiver(authNamespace, "market-deployment", "appstore", "market-sa")
	service(authNamespace, marketBackend, "appstore", 81, 8080)
	receiver(authNamespace, authBackend, authBackend, authBackend)
	service(authNamespace, authBackend, authBackend, 9091, 9091)
	create(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: defaultGatewayNS, UID: "gateway-space"}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}})
	proxySA := &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: defaultGatewayNS, Name: "app-gateway-proxy", UID: "proxy-sa"}}
	create(proxySA)
	create(&apps.Deployment{ObjectMeta: meta.ObjectMeta{Namespace: defaultGatewayNS, Name: "proxy", UID: "proxy-work", Labels: map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name": "app-gateway", "gateway.envoyproxy.io/owning-gateway-namespace": defaultGatewayNS,
		"app.kubernetes.io/managed-by": "envoy-gateway", "app.kubernetes.io/component": "proxy",
	}}, Spec: apps.DeploymentSpec{Template: core.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Annotations: map[string]string{"linkerd.io/inject": "enabled"}}, Spec: core.PodSpec{ServiceAccountName: proxySA.Name}}}})
	digest := (access.Instance{Namespace: defaultGatewayNS, NamespaceUID: "gateway-space", NamespaceType: "Platform", Owner: "platform", Application: "app-gateway", Account: proxySA.Name, AccountUID: proxySA.UID, WorkloadUID: "proxy-work", InstallationUID: "proxy-work"}).Digest()
	for _, dst := range settingsTargets {
		want := entryReceivers[dst.service]
		receiver(dst.namespace, want.deployment, want.app, want.account)
		service(dst.namespace, dst.service, want.app, dst.port, want.target)
		create(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: dst.namespace, Name: want.account}})
		release, err := access.GatewayRelease(dst.policy)
		require.NoError(t, err)
		for _, o := range []*unstructured.Unstructured{release.Set, release.Policy} {
			o.SetUID(types.UID(o.GetName()))
			o.SetGeneration(1)
			o.Object["status"] = map[string]any{"publication": map[string]any{"uid": o.GetName()}}
		}
		receiverPin := map[string]any{"workloadUID": dst.namespace + "-" + want.deployment, "accountUID": dst.namespace + "-" + want.account, "namespaceUID": "namespace", "serviceUID": "svc", "port": int64(dst.port), "targetPort": int64(dst.port), "selector": map[string]any{"app": want.app}}
		require.NoError(t, unstructured.SetNestedMap(release.Set.Object, receiverPin, "status", "publication", "receiver"))
		release.Policy.Object["status"] = map[string]any{
			"publication": map[string]any{"uid": dst.policy, "targetUID": release.Set.GetName(), "sourceDigest": digest},
			"phase":       "Applied", "observedGeneration": int64(1), "matchedInstances": int64(1),
			"validUntil": now.Add(8 * time.Minute).Format(time.RFC3339), "identities": map[string]any{"os-gateway": digest},
		}
		create(release.Set)
		create(release.Policy)
	}
	users := []string{"alice", "bob", "guest"}
	names := map[string]string{}
	for _, user := range users {
		ns := "user-space-" + user
		names[ns] = user + "-space/false"
		create(&core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns, UID: types.UID(user + "-space"), Labels: map[string]string{"bytetrade.io/ns-type": "user-space", "bytetrade.io/ns-owner": user}}, Status: core.NamespaceStatus{Phase: core.NamespaceActive}})
		annotations := map[string]string{"bytetrade.io/zone": user + ".example.org"}
		if user == "guest" {
			annotations = map[string]string{"bytetrade.io/is-ephemeral": "true", "bytetrade.io/creator": "alice"}
		}
		create(&iam.User{ObjectMeta: meta.ObjectMeta{Name: user, Annotations: annotations}})
		receiver(ns, "wizard", "wizard", "bfl-wizard")
		service(ns, "wizard", "wizard", 80, 80)
		if user == "guest" {
			continue
		}
		receiver(ns, "authelia-deployment", "authelia", "bfl-login")
		service(ns, "authelia-svc", "authelia", 80, 80)
		receiver(ns, "olares-app-deployment", "olares-app", "system-frontend")
		for name, target := range map[string]int32{"edge-desktop": 91, "settings-service": 86, "headscale-svc": 85, "files-fe-service": 88, "vault-service": 89, "appstore-fe-service": 90, "dashboard-service": 81, "share-fe-service": 92, "control-hub-service": 82} {
			service(ns, name, "olares-app", 80, target)
		}
		service(ns, "market-open", "olares-app", 3010, 3011)
		service(ns, "profile-service", "olares-app", 80, 83, 3000, 8090)
	}
	require.NoError(t, SyncSystemEntries(ctx, c, ctl, names, now))
	for _, user := range users {
		_, err := seedSystemEntries(ctx, c, reconcile.Request{NamespacedName: client.ObjectKey{Name: user}})
		require.NoError(t, err)
	}
	require.NoError(t, SyncSystemEntries(ctx, c, ctl, names, now))
	require.Equal(t, "writer", ctl.Annotations[access.Group+"/entry-writer"])
	// A registry with copied management labels and a foreign hostname must
	// not gain writer authority, even for another valid system receiver.
	forged := &srr.SharedRouteRegistry{}
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "user-space-alice", Name: "sys-files"}, forged))
	original := forged.DeepCopy()
	forged.Spec.HostPatterns = []string{"files.bob.example.org"}
	require.NoError(t, c.Update(ctx, forged))
	candidate := ctl.DeepCopy()
	delete(candidate.Annotations, access.Group+"/entry-routes")
	require.NoError(t, SyncSystemEntries(ctx, c, candidate, names, now))
	require.NotContains(t, candidate.Annotations[access.Group+"/entry-routes"], string(forged.UID))
	require.Contains(t, candidate.Annotations[access.Group+"/entry-routes"], "user-space-bob-sys-files")
	original.ResourceVersion = forged.ResourceVersion
	require.NoError(t, c.Update(ctx, original))
	require.NoError(t, SyncSystemEntries(ctx, c, ctl, names, now))
	for _, user := range users {
		ns := "user-space-" + user
		require.Equal(t, user+"-space/true", names[ns])
		var list srr.SharedRouteRegistryList
		require.NoError(t, c.List(ctx, &list, client.InNamespace(ns)))
		if user == "guest" {
			require.Len(t, list.Items, 1)
		} else {
			require.Len(t, list.Items, 13)
		}
		for i := range list.Items {
			r := &list.Items[i]
			p, err := entryDependencies(ctx, c, r, ctl.UID, now)
			require.NoError(t, err, r.Name)
			require.NotNil(t, p.business)
			if r.Name == "sys-market" {
				rules, _, err := unstructured.NestedSlice(p.business.Object, "spec", "rules")
				require.NoError(t, err)
				require.Len(t, rules, 2)
				open := rules[1].(map[string]any)
				require.Equal(t, []any{map[string]any{"method": "POST", "path": map[string]any{"type": "Exact", "value": "/app-store/api/v2/apps/open"}}}, open["matches"])
				require.Equal(t, []any{map[string]any{"group": "", "kind": "Service", "name": "market-desktop", "namespace": "os-framework", "port": int64(81), "weight": int64(1)}}, open["backendRefs"])
				require.NotNil(t, p.policy)
			}
			if r.Name != "sys-auth" && r.Name != "sys-wizard" {
				require.NotNil(t, p.policy)
			}
			_, err = entryDependencies(ctx, c, r, ctl.UID, now.Add(6*time.Minute))
			require.Error(t, err)
		}
	}
	grant := func() *unstructured.Unstructured {
		o := receiverGrant()
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), o))
		return o
	}
	before := grant().GetResourceVersion()
	require.NoError(t, SyncSystemEntries(ctx, c, ctl, names, now.Add(time.Minute)))
	require.Equal(t, before, grant().GetResourceVersion())
	require.NoError(t, SyncSystemEntries(ctx, c, ctl, names, now.Add(4*time.Minute)))
	require.NotEqual(t, before, grant().GetResourceVersion())
	var svc core.Service
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "user-space-alice", Name: "settings-service"}, &svc))
	svc.Spec.Ports[0].TargetPort = intstr.FromInt(91)
	require.NoError(t, c.Update(ctx, &svc))
	get := func(user string) error {
		var r srr.SharedRouteRegistry
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "user-space-" + user, Name: "sys-settings"}, &r))
		_, err := entryDependencies(ctx, c, &r, ctl.UID, now.Add(5*time.Minute))
		return err
	}
	secrets, err := access.GatewayRelease("gateway-settings-secrets")
	require.NoError(t, err)
	policy := secrets.Policy
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(policy), policy))
	for _, phase := range []string{"Blocked", "Applied"} {
		require.NoError(t, unstructured.SetNestedField(policy.Object, phase, "status", "phase"))
		require.NoError(t, c.Update(ctx, policy))
		if phase == "Blocked" {
			require.ErrorContains(t, get("bob"), "not applied")
		} else {
			require.NoError(t, get("bob"))
		}
	}
	g := new(unstructured.Unstructured)
	g.SetGroupVersionKind(referenceGrantGVK)
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: "os-protected", Name: "entry-settings-secrets-user-space-bob"}, g))
	wantGrant := g.DeepCopy()
	g.Object["spec"] = entryServiceGrant("user-space-bob", "infisical-service")
	require.NoError(t, c.Update(ctx, g))
	require.ErrorContains(t, get("bob"), "unbound Settings grant")
	g.Object["spec"] = wantGrant.Object["spec"]
	require.NoError(t, c.Update(ctx, g))
	require.NoError(t, get("bob"))
	require.Error(t, get("alice"))
	require.NoError(t, get("bob"))
	require.NoError(t, SyncSystemEntries(ctx, c, ctl, names, now.Add(5*time.Minute)))
	require.NotContains(t, grant().GetAnnotations(), access.Group+"/user-space-alice-sys-settings")
	require.NoError(t, get("bob"))
	require.NoError(t, c.Delete(ctx, proxySA))
	create(&core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: defaultGatewayNS, Name: proxySA.Name, UID: "replaced"}})
	require.ErrorContains(t, get("bob"), "not applied")
	// Pod labels or a forged owner name alone cannot publish a node IP.
	spec := core.PodSpec{HostNetwork: true, NodeName: "node", ServiceAccountName: entryProxy, Containers: []core.Container{{Name: "proxy", Command: []string{"/l4-bfl-proxy"}, Image: image, Env: []core.EnvVar{{Name: "TRAFFIC_ENTRY_MTLS", Value: "true"}}}}}
	d := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: entryProxy, Namespace: "os-network"}, Spec: apps.DeploymentSpec{Template: core.PodTemplateSpec{Spec: spec}}}
	create(d)
	ref := func(kind string, o client.Object) []meta.OwnerReference {
		return []meta.OwnerReference{{APIVersion: "apps/v1", Kind: kind, Name: o.GetName(), UID: o.GetUID(), Controller: ptr.To(true)}}
	}
	rs := &apps.ReplicaSet{ObjectMeta: meta.ObjectMeta{Name: "replicas", Namespace: d.Namespace, OwnerReferences: ref("Deployment", d)}}
	create(rs)
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "l4", Namespace: d.Namespace, Labels: map[string]string{"app": entryProxy}, OwnerReferences: ref("ReplicaSet", rs)}, Spec: spec, Status: core.PodStatus{Phase: core.PodRunning, HostIP: "10.0.0.1", PodIP: "10.0.0.1"}}
	create(pod)
	other := pod.DeepCopy()
	other.Name = "untrusted"
	other.UID = "forged"
	other.ResourceVersion = ""
	other.OwnerReferences[0].UID = "fake"
	other.Status.HostIP = "10.0.0.2"
	other.Status.PodIP = "10.0.0.2"
	create(other)
	hosts, err := entryHosts(ctx, c, ctl.UID)
	require.NoError(t, err)
	require.Equal(t, []string{"10.0.0.1"}, hosts)
	// Upgrades keep the CLI tag. A tag alone does not establish a running identity.
	const tag = "beclab/l4-bfl-proxy:v1"
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(release), release))
	release.Data["proxyTag"] = tag
	require.NoError(t, c.Update(ctx, release))
	d.Spec.Template.Spec.Containers[0].Image = tag
	require.NoError(t, c.Update(ctx, d))
	pod.Spec.Containers[0].Image = tag
	require.NoError(t, c.Update(ctx, pod))
	for _, tc := range []struct {
		id      string
		allowed bool
	}{
		{"", false}, {"beclab/l4-bfl-proxy@sha256:" + strings.Repeat("0", 64), false},
		{"docker-pullable://docker.io/" + image, true}, {image, true},
	} {
		pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "proxy", ImageID: tc.id}}
		require.NoError(t, c.Status().Update(ctx, pod))
		hosts, err = entryHosts(ctx, c, ctl.UID)
		require.NoError(t, err)
		require.Equal(t, tc.allowed, len(hosts) == 1, tc.id)
	}
	d.Spec.Template.Spec.Containers[0].Image = "beclab/l4-bfl-proxy:other"
	require.NoError(t, c.Update(ctx, d))
	hosts, err = entryHosts(ctx, c, ctl.UID)
	require.NoError(t, err)
	require.Empty(t, hosts)
}
