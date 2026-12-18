//go:build accessenvtest

package projection

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/testdata/guard"
	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestPackagedMeshStorage(t *testing.T) {
	require.NotEmpty(t, os.Getenv("KUBEBUILDER_ASSETS"))
	env := &envtest.Environment{UseExistingCluster: ptr.To(false), ErrorIfCRDPathMissing: true}
	for _, gvr := range meshResources {
		env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, "../../../../app-gateway/.olares/config/cluster/crds/"+gvr.Resource+"."+gvr.Group+".yaml")
	}
	paths, err := filepath.Glob("../../../.olares/config/cluster/crds/*.access.olares.io.yaml")
	require.NoError(t, err)
	require.Len(t, paths, 3)
	env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, paths...)
	env.CRDDirectoryPaths = append(env.CRDDirectoryPaths, "../../../.olares/config/cluster/crds/app.bytetrade.io_applications.yaml")
	cfg, err := env.Start()
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	require.NoError(t, err)
	cfg.QPS, cfg.Burst = 100, 100
	k, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	dc, err := dynamic.NewForConfig(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	ns, err := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: apiListener().Namespace}}, metav1.CreateOptions{})
	require.NoError(t, err)
	for _, o := range platformRoutes(t) {
		o.SetNamespace(ns.Name)
		_, err := dc.Resource(meshResources[o.GetKind()]).Namespace(ns.Name).Create(ctx, &o, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: metav1.FieldValidationStrict})
		require.NoError(t, err, o.GetKind())
	}
	h := meshFixture(t, ns.UID)
	converge := func(grants []Grant, writes int) {
		t.Helper()
		for i := 0; i <= writes; i++ {
			stable, err := h.Reconcile(ctx, k, dc, grants)
			require.NoError(t, err)
			require.Equal(t, i == writes, stable, "step %d", i)
		}
		expected, err := Mesh(h.Listeners, grants)
		require.NoError(t, err)
		index := indexMesh(expected)
		got, err := h.inventory(ctx, dc, index)
		require.NoError(t, err)
		require.Len(t, got, len(index))
		for key, o := range got {
			require.Equal(t, index[key].Object["spec"], o.Object["spec"])
		}
	}
	converge(h.Catalog, 4)
	converge(h.Catalog, 0)
	authz := dc.Resource(meshResources["AuthorizationPolicy"]).Namespace(ns.Name)
	get := func() *unstructured.Unstructured {
		o, err := authz.Get(ctx, h.Catalog[0].routeName(), metav1.GetOptions{})
		require.NoError(t, err)
		return o
	}
	old := get()
	converge(h.Catalog[1:], 1)
	require.Equal(t, old.GetResourceVersion(), get().GetResourceVersion())
	converge(nil, 3)
	converge(nil, 0)
	t.Run("large revocation keeps the readback barrier between layers", func(t *testing.T) {
		original := h
		defer func() { h = original }()
		h.Catalog = nil
		for i := range 33 {
			g := original.Catalog[0]
			g.Match.Path = fmt.Sprintf("/items/%d", i)
			h.Catalog = append(h.Catalog, g)
		}
		h.Digest, err = h.CatalogDigest()
		require.NoError(t, err)
		converge(h.Catalog, 6)
		// Change the shared identities across all routes in two bounded
		// passes without detaching any still-valid authorization.
		two := append([]Grant{}, h.Catalog...)
		for _, g := range h.Catalog {
			g.Namespace = "user-space-bob"
			two = append(two, g)
		}
		h.Catalog = two
		h.Digest, err = h.CatalogDigest()
		require.NoError(t, err)
		converge(two, 2)
		converge(two[:33], 2)
		for _, want := range [][3]int{{1, 33, 33}, {0, 33, 33}, {0, 1, 33}, {0, 0, 33}, {0, 0, 1}, {0, 0, 0}} {
			stable, err := h.Reconcile(ctx, k, dc, nil)
			require.NoError(t, err)
			require.False(t, stable)
			for i, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication", "HTTPRoute"} {
				list, err := dc.Resource(meshResources[kind]).Namespace(ns.Name).List(ctx, metav1.ListOptions{})
				require.NoError(t, err)
				require.Len(t, list.Items, want[i])
			}
		}
		converge(nil, 0)
	})
	t.Run("same path keeps separate method grants", func(t *testing.T) {
		original := h
		defer func() { h = original }()
		h.Catalog = nil
		for _, method := range []string{"GET", "OPTIONS", "TRACE"} {
			g := original.Catalog[0]
			g.Match = access.HTTPMatch{Method: method, Path: "/items"}
			h.Catalog = append(h.Catalog, g)
		}
		h.Digest, err = h.CatalogDigest()
		require.NoError(t, err)
		converge(h.Catalog, 3) // one readback barrier per dependency layer
		routes := dc.Resource(meshResources["HTTPRoute"]).Namespace(ns.Name)
		for _, g := range h.Catalog {
			route, err := routes.Get(ctx, g.routeName(), metav1.GetOptions{})
			require.NoError(t, err)
			rules, _, err := unstructured.NestedSlice(route.Object, "spec", "rules")
			require.NoError(t, err)
			require.Equal(t, []any{object{"matches": []any{object{"method": g.Match.Method, "path": object{"type": "Exact", "value": "/items"}}}}}, rules)
		}
		converge(h.Catalog[1:], 3)
		converge(nil, 3) // both obsolete grants are detached in the same layer
		converge(nil, 0)
	})
	t.Run("path matchers retain distinct authorization and withdraw cleanly", func(t *testing.T) {
		original := h
		defer func() { h = original }()
		h.Catalog = nil
		for _, m := range []access.HTTPMatch{
			{Method: "GET", PathType: "PathPrefix", Path: "/api/items"},
			{Method: "GET", PathType: "RegularExpression", Path: "^/api/[^/]+/read$"},
			{Method: "POST", PathType: "RegularExpression", Path: "^/api/(v1|v2)/[0-9]+$"},
		} {
			g := original.Catalog[0]
			g.Match = m
			h.Catalog = append(h.Catalog, g)
		}
		h.Digest, err = h.CatalogDigest()
		require.NoError(t, err)
		converge(h.Catalog, 3) // one readback barrier per dependency layer
		converge(h.Catalog, 0)
		converge(h.Catalog[1:], 3)
		converge(nil, 3) // both obsolete grants are detached in the same layer
		converge(nil, 0)
	})
	t.Run("watch repair and restart", func(t *testing.T) {
		control, err := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: access.Namespace, Annotations: map[string]string{access.NamespacesKey: fmt.Sprintf("{%q:%q}", h.Name, string(h.UID)+"/true")}}}, metav1.CreateOptions{})
		require.NoError(t, err)
		base, err := Baseline(h.Name)
		require.NoError(t, err)
		network := h.Handoff
		network.Digest = Digest([]net.NetworkPolicy{base, meshIngress(h.Name)})
		installation := Installation{Network: []Handoff{network}, Mesh: []MeshHandoff{h}}
		restricted := executorConfig(t, ctx, k, cfg, &installation)
		for _, role := range access.WriterRoles() {
			if role.Name == access.Executor {
				continue
			}
			_, err = k.CoreV1().ServiceAccounts(access.Namespace).Create(ctx, &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: role.Name}}, metav1.CreateOptions{})
			require.NoError(t, err)
		}
		a, digest, err := (access.Registry{Client: k}).Platform(ctx, control.UID)
		require.NoError(t, err)
		projectionGuard(t, ctx, k, restricted, a, control.UID, digest)
		require.ErrorContains(t, Run(ctx, cfg, control.UID), "dedicated executor")
		require.ErrorContains(t, runManager(ctx, restricted, control.UID, "stale", "invalid"), "dedicated executor")
		limited, err := kubernetes.NewForConfig(restricted)
		require.NoError(t, err)
		_, err = limited.CoreV1().Secrets(access.Namespace).List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err))
		_, err = limited.CoreV1().Namespaces().Update(ctx, control, metav1.UpdateOptions{})
		require.True(t, apierrors.IsForbidden(err))
		_, err = limited.NetworkingV1().NetworkPolicies("default").List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err))
		_, err = limited.CoordinationV1().Leases(access.Namespace).Get(ctx, access.Executor, metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err))
		policies := k.NetworkingV1().NetworkPolicies(h.Name)
		transport := meshIngress(h.Name)
		transport.Labels = map[string]string{"app.kubernetes.io/managed-by": access.Executor, "access.olares.io/network-uid": string(h.UID)}
		transport.Annotations = map[string]string{"access.olares.io/network-installation": string(control.UID)}
		p, err := policies.Create(ctx, &transport, metav1.CreateOptions{})
		require.NoError(t, err)
		r := access.Registry{Client: limited}
		require.NoError(t, CheckTransport(ctx, r, h.Name, h.UID, control.UID))
		require.Error(t, CheckTransport(ctx, r, h.Name, h.UID, "stale"))
		run := func(restart bool) {
			runCtx, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() {
				// Controller metric names are process-global. Use a new name
				// when restarting against the same installation and API server.
				if restart {
					done <- runManager(runCtx, restricted, control.UID, a.Writers[access.Executor], access.Executor+"-restart")
					return
				}
				done <- Run(runCtx, restricted, control.UID)
			}()
			defer func() {
				stop()
				select {
				case err := <-done:
					if err != nil {
						require.ErrorIs(t, err, context.Canceled)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("manager did not stop")
				}
			}()
			p.Spec.Ingress = []net.NetworkPolicyIngressRule{{}}
			p, err = policies.Update(ctx, p, metav1.UpdateOptions{})
			require.NoError(t, err)
			require.Error(t, CheckTransport(ctx, r, h.Name, h.UID, control.UID))
			require.Never(t, func() bool { return CheckTransport(ctx, r, h.Name, h.UID, control.UID) == nil }, time.Second, 50*time.Millisecond)
			p.Spec = transport.Spec
			p, err = policies.Update(ctx, p, metav1.UpdateOptions{})
			require.NoError(t, err)
			require.NoError(t, CheckTransport(ctx, r, h.Name, h.UID, control.UID))
		}
		run(false)
		run(true)
		leases, err := k.CoordinationV1().Leases(access.Namespace).List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Empty(t, leases.Items)
	})
}

func executorConfig(t *testing.T, ctx context.Context, k kubernetes.Interface, cfg *rest.Config, i *Installation) *rest.Config {
	t.Helper()
	create := metav1.CreateOptions{}
	accounts := k.CoreV1().ServiceAccounts(access.Namespace)
	meta := metav1.ObjectMeta{Name: access.Executor, Namespace: access.Namespace}
	_, err := accounts.Create(ctx, &core.ServiceAccount{ObjectMeta: meta}, create)
	require.NoError(t, err)
	p, err := i.Permissions()
	require.NoError(t, err)
	roles := k.RbacV1()
	for j, role := range p.Roles {
		_, err = roles.Roles(role.Namespace).Create(ctx, &role, create)
		require.NoError(t, err)
		_, err = roles.RoleBindings(role.Namespace).Create(ctx, &p.Bindings[j], create)
		require.NoError(t, err)
	}
	_, err = roles.ClusterRoles().Create(ctx, &p.Namespaces, create)
	require.NoError(t, err)
	_, err = roles.ClusterRoleBindings().Create(ctx, &p.Reader, create)
	require.NoError(t, err)
	token, err := accounts.CreateToken(ctx, access.Executor, &auth.TokenRequest{Spec: auth.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(600))}}, create)
	require.NoError(t, err)
	restricted := rest.AnonymousClientConfig(cfg)
	restricted.BearerToken = token.Status.Token
	restricted.QPS, restricted.Burst = 100, 100
	return restricted
}

// Projection fixtures supply the workload status normally written by a kubelet.
// The separate writer admission test exercises the real admission handler.
func projectionGuard(t *testing.T, ctx context.Context, k kubernetes.Interface, cfg *rest.Config, a access.Authority, uid types.UID, digest string) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var review admission.AdmissionReview
		if json.NewDecoder(r.Body).Decode(&review) != nil || review.Request == nil {
			http.Error(w, "invalid review", 400)
			return
		}
		// Only the isolated fixture administrator may seed data. Every
		// projection from the executor uses the enrolled account and fence.
		request := review.Request
		caller := request.UserInfo
		allowed := slices.Contains(caller.Groups, "system:masters")
		if caller.Username == "system:serviceaccount:"+access.Namespace+":"+access.Executor && caller.UID == string(a.Writers[access.Executor]) {
			if request.Resource.Group == access.Group {
				allowed = a.Writers.Check(*request) == nil
			} else {
				allowed = a.Admit(r.Context(), access.Registry{Client: k}, *request, time.Now())
			}
		}
		review.Response = &admission.AdmissionResponse{UID: request.UID, Allowed: allowed}
		review.Request = nil
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(review); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	hooks, local := guard.Install(t, a, uid, digest, server)
	local(cfg)
	_, err := k.AdmissionregistrationV1().ValidatingWebhookConfigurations().Create(ctx, hooks, metav1.CreateOptions{})
	require.NoError(t, err)
}
