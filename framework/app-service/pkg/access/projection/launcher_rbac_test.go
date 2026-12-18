//go:build accessenvtest

package projection

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/access/internal/meshtest"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/releaseutil"
	reg "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authorization/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"os"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"
	"strings"
	"time"
)

func TestLauncherActivationPermissions(t *testing.T) {
	must := func(err error) { t.Helper(); require.NoError(t, err) }
	env := envtest.Environment{UseExistingCluster: ptr.To(false)}
	cfg, err := env.Start()
	must(err)
	defer func() { must(env.Stop()) }()
	if !strings.HasPrefix(cfg.Host, "https://127.0.0.1:") {
		t.Fatal("not isolated loopback")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	defer cancel()
	k := kubernetes.NewForConfigOrDie(cfg)
	co := metav1.CreateOptions{}
	r := k.RbacV1()
	for _, n := range []string{"os-platform", "os-network", "user-space-other", "user-space-alice", "user-space-bob"} {
		_, e := k.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: n}}, co)
		must(e)
	}
	data, e := os.ReadFile("../../../../bfl/.olares/config/launcher/templates/bfl_deploy.yaml")
	must(e)
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "launcher"}, Templates: []*chart.File{{Name: "templates/bfl_deploy.yaml", Data: data}}}
	controller, err := loader.Load("../../../../../build/base-package/wizard/config/traffic-policy-controller")
	must(err)
	values, err := chartutil.ToRenderValues(controller, map[string]any{"accountUID": "account", "revision": "unit", "image": "beclab/app-service@sha256:" + strings.Repeat("a", 64), "helmInstaller": "installer|uid"}, chartutil.ReleaseOptions{Name: "traffic-policy-controller", Namespace: "os-app-access", IsInstall: true}, nil)
	must(err)
	files, err := engine.RenderWithClientProvider(controller, values, meshtest.Lookup(t))
	must(err)
	const deploy = "../../../../app-gateway/.olares/config/cluster/deploy/"
	guard, err := os.ReadFile("../../../../bfl/.olares/config/cluster/deploy/activation-guard.yaml")
	must(err)
	channel, err := os.ReadFile(deploy + "entry-channel.yaml")
	must(err)
	guardChart := &chart.Chart{Metadata: &chart.Metadata{Name: "entry"}, Templates: []*chart.File{
		{Name: "templates/guard.yaml", Data: guard},
		{Name: "templates/entry-channel.yaml", Data: channel},
		{Name: "templates/image.txt", Data: []byte(`{{ include "olares.entry.proxyImage" . }}`)},
	}}
	rendered, err := engine.RenderWithClientProvider(guardChart, chartutil.Values{"Release": map[string]any{"Namespace": "os-framework"}}, meshtest.Lookup(t))
	must(err)
	digest := rendered["entry/templates/image.txt"]
	require.Regexp(t, "^beclab/l4-bfl-proxy@sha256:[a-f0-9]{64}$", digest)
	for _, doc := range releaseutil.SplitManifests(files[controller.Name()+"/templates/controller.yaml"] + "\n---\n" + rendered["entry/templates/guard.yaml"]) {
		var obj struct {
			Kind     string
			Metadata struct{ Name string }
		}
		must(yaml.Unmarshal([]byte(doc), &obj))
		if obj.Metadata.Name != "olares-mesh-transport" && obj.Metadata.Name != "launcher-activation.olares.io" {
			continue
		}
		switch obj.Kind {
		case "ValidatingAdmissionPolicy":
			var pol reg.ValidatingAdmissionPolicy
			must(yaml.Unmarshal([]byte(doc), &pol))
			_, e = k.AdmissionregistrationV1().ValidatingAdmissionPolicies().Create(ctx, &pol, co)
			must(e)
		case "ValidatingAdmissionPolicyBinding":
			var binding reg.ValidatingAdmissionPolicyBinding
			must(yaml.Unmarshal([]byte(doc), &binding))
			_, e = k.AdmissionregistrationV1().ValidatingAdmissionPolicyBindings().Create(ctx, &binding, co)
			must(e)
		}
	}
	for _, name := range []string{"alice", "bob"} {
		ns := "user-space-" + name
		suffix := "@sha256:" + strings.Repeat("a", 64)
		vals := map[string]any{"rootPath": "/data", "userspace": map[string]any{}, "bfl": map[string]any{"admin_user": name == "alice", "username": name}, "trafficEntry": map[string]any{"bflImage": "beclab/bfl" + suffix, "proxyImage": digest, "bflAppList": true}}
		out, err := engine.RenderWithClientProvider(ch, chartutil.Values{"Values": vals, "Release": map[string]any{"Name": "launcher-" + name, "Namespace": ns, "IsInstall": true, "IsUpgrade": false}}, meshtest.Lookup(t, meshtest.Entry(digest)))
		must(err)
		sa := ""
		agent := false
		for _, doc := range releaseutil.SplitManifests(out["launcher/templates/bfl_deploy.yaml"]) {
			var m metav1.TypeMeta
			must(yaml.Unmarshal([]byte(doc), &m))
			switch m.Kind {
			case "StatefulSet":
				var x apps.StatefulSet
				must(yaml.Unmarshal([]byte(doc), &x))
				sa = x.Spec.Template.Spec.ServiceAccountName
				readonly := false
				for _, c := range x.Spec.Template.Spec.Containers {
					for _, v := range c.Env {
						if v.Name == "TRAFFIC_ENTRY_L4_READ_ONLY" && v.Value == "true" {
							readonly = true
						}
					}
				}
				if readonly != (name == "bob") {
					t.Errorf("%s wrong L4 mode", name)
				}
			case "ServiceAccount":
				var x core.ServiceAccount
				must(yaml.Unmarshal([]byte(doc), &x))
				if x.Name == "reverse-proxy-agent" {
					agent = x.AutomountServiceAccountToken != nil && !*x.AutomountServiceAccountToken
				}
				_, e = k.CoreV1().ServiceAccounts(ns).Create(ctx, &x, co)
				must(e)
			case "ClusterRole":
				var x rbac.ClusterRole
				must(yaml.Unmarshal([]byte(doc), &x))
				_, e = r.ClusterRoles().Create(ctx, &x, co)
				must(e)
			case "ClusterRoleBinding":
				var x rbac.ClusterRoleBinding
				must(yaml.Unmarshal([]byte(doc), &x))
				_, e = r.ClusterRoleBindings().Create(ctx, &x, co)
				must(e)
			case "Role":
				var x rbac.Role
				must(yaml.Unmarshal([]byte(doc), &x))
				_, e = r.Roles(x.Namespace).Create(ctx, &x, co)
				must(e)
			case "RoleBinding":
				var x rbac.RoleBinding
				must(yaml.Unmarshal([]byte(doc), &x))
				_, e = r.RoleBindings(x.Namespace).Create(ctx, &x, co)
				must(e)
			}
		}
		if sa != "bytetrade-controller" {
			t.Fatal("unexpected BFL identity")
		}
		p := rest.CopyConfig(cfg)
		p.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:" + ns + ":" + sa, Groups: []string{"system:authenticated", "system:serviceaccounts", "system:serviceaccounts:" + ns}}
		client := kubernetes.NewForConfigOrDie(p)
		allowed := func(ns, n, v string) bool {
			a, e := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &auth.SelfSubjectAccessReview{Spec: auth.SelfSubjectAccessReviewSpec{ResourceAttributes: &auth.ResourceAttributes{Group: "apps", Version: "v1", Resource: "deployments", Namespace: ns, Verb: v, Name: n}}}, co)
			must(e)
			return a.Status.Allowed
		}
		deadline := time.Now().Add(6 * time.Second)
		for !allowed(ns, "wizard", "get") || !allowed(ns, "reverse-proxy-agent", "patch") || name == "alice" && !allowed("os-network", "l4-bfl-proxy", "patch") {
			if time.Now().After(deadline) {
				t.Fatal("RBAC controls not ready")
			}
			time.Sleep(time.Millisecond * 100)
		}
		if !agent {
			t.Errorf("%s missing isolated agent account", name)
		}
		pod := core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "probe-agent", Namespace: ns, Labels: map[string]string{"app": "reverse-proxy-agent"}}, Spec: core.PodSpec{ServiceAccountName: sa, Containers: []core.Container{{Name: "agent", Image: "local/probe:v1"}}}}
		dry := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}
		require.Eventually(t, func() bool {
			_, err := k.CoreV1().Pods(ns).Create(ctx, &pod, dry)
			return err != nil && strings.Contains(err.Error(), "Mesh workloads require an injected inbound proxy")
		}, 10*time.Second, 100*time.Millisecond)
		pod.Spec.ServiceAccountName = "reverse-proxy-agent"
		_, err = k.CoreV1().Pods(ns).Create(ctx, &pod, dry)
		must(err)
		for _, tc := range []struct {
			space, resource string
			want            bool
		}{
			{"os-network", "l4-bfl-proxy", name == "alice"}, {ns, "reverse-proxy-agent", true}, {ns, "wizard", true},
			{"os-network", "other", false}, {ns, "other", false}, {"user-space-other", "reverse-proxy-agent", false}, {"user-space-other", "wizard", false},
		} {
			s, n := tc.space, tc.resource
			body := []byte(fmt.Sprintf(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"%s","namespace":"%s"},"spec":{"selector":{"matchLabels":{"app":"probe"}},"template":{"metadata":{"labels":{"app":"probe"}},"spec":{"containers":[{"name":"probe","image":"local/probe:v1"}]}}}}`, n, s))
			opts := metav1.PatchOptions{FieldManager: "probe", DryRun: []string{metav1.DryRunAll}}
			if n == "l4-bfl-proxy" && !tc.want {
				live, err := client.AppsV1().Deployments(s).Get(ctx, n, metav1.GetOptions{})
				must(err)
				require.Equal(t, digest, live.Spec.Template.Spec.Containers[0].Image)
				_, err = client.AppsV1().Deployments(s).Update(ctx, live, metav1.UpdateOptions{})
				require.True(t, kerrors.IsForbidden(err))
				continue
			}
			if tc.want && n != "wizard" {
				require.Eventually(t, func() bool {
					_, err := client.AppsV1().Deployments(s).Patch(ctx, n, types.ApplyPatchType, body, opts)
					return err != nil && strings.Contains(err.Error(), "launcher-activation.olares.io")
				}, 6*time.Second, 100*time.Millisecond, "untrusted deployment admitted")
				var target apps.Deployment
				must(json.Unmarshal(body, &target))
				target.Labels = map[string]string{"app": n, "applications.app.bytetrade.io/owner": name}
				target.Spec.Selector.MatchLabels["app"] = n
				target.Spec.Template.Labels["app"] = n
				spec := &target.Spec.Template.Spec
				spec.ServiceAccountName = n
				spec.AutomountServiceAccountToken = ptr.To(false)
				spec.Containers = []core.Container{{Name: "agent", Image: "beclab/reverse-proxy:v0.1.12"}}
				if n == "l4-bfl-proxy" {
					spec.HostNetwork = true
					spec.AutomountServiceAccountToken = ptr.To(true)
					spec.Containers = []core.Container{{Name: "proxy", Image: digest, Command: []string{"/l4-bfl-proxy"}, Env: []core.EnvVar{{Name: "TRAFFIC_ENTRY_MTLS", Value: "true"}}}}
				}
				body, err = json.Marshal(target)
				must(err)
				bad := target.DeepCopy()
				bad.Spec.Template.Spec.ServiceAccountName = "bytetrade-controller"
				forged, err := json.Marshal(bad)
				must(err)
				_, err = client.AppsV1().Deployments(s).Patch(ctx, n, types.ApplyPatchType, forged, opts)
				require.ErrorContains(t, err, "launcher-activation.olares.io")
				ds := client.AppsV1().Deployments(s)
				opts.DryRun = nil
				created, err := ds.Patch(ctx, n, types.ApplyPatchType, body, opts)
				must(err)
				require.NotEmpty(t, created.UID)
				target.UID, target.ResourceVersion = created.UID, created.ResourceVersion
				if n == "reverse-proxy-agent" {
					spec.Containers[0].Args = []string{"tunnel", "run"}
				}
				update, err := json.Marshal(target)
				must(err)
				live, err := ds.Patch(ctx, n, types.ApplyPatchType, update, opts)
				must(err)
				require.Equal(t, created.UID, live.UID)
				if n == "reverse-proxy-agent" {
					require.Equal(t, []string{"tunnel", "run"}, live.Spec.Template.Spec.Containers[0].Args)
					must(ds.Delete(ctx, n, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &live.UID, ResourceVersion: &live.ResourceVersion}}))
					next, err := ds.Patch(ctx, n, types.ApplyPatchType, body, opts)
					must(err)
					require.NotEqual(t, live.UID, next.UID)
					_, err = ds.Patch(ctx, n, types.ApplyPatchType, update, opts)
					require.Error(t, err)
				}
				continue
			}
			_, e = k.AppsV1().Deployments(s).Patch(ctx, n, types.ApplyPatchType, body, opts)
			must(e)
			if n == "wizard" {
				_, e = k.AppsV1().Deployments(s).Patch(ctx, n, types.ApplyPatchType, body, metav1.PatchOptions{FieldManager: "probe"})
				must(e)
				e = client.AppsV1().Deployments(s).Delete(ctx, n, metav1.DeleteOptions{})
				if tc.want {
					_, err := client.AppsV1().Deployments(s).Get(ctx, n, metav1.GetOptions{})
					require.True(t, kerrors.IsNotFound(err))
				}
			} else {
				_, e = client.AppsV1().Deployments(s).Patch(ctx, n, types.ApplyPatchType, body, opts)
			}

			if tc.want && e != nil || !tc.want && !kerrors.IsForbidden(e) {
				t.Errorf("%s %s/%s allowed=%v: %v", name, s, n, tc.want, e)
			}
		}
		if !allowed("os-network", "l4-bfl-proxy", "get") || allowed(ns, "", "create") || allowed("os-network", "", "create") || allowed(ns, "bfl", "delete") {
			t.Errorf("unexpected permissions for %s", name)
		}
	}
}
