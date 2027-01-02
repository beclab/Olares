package webhook

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	"helm.sh/helm/v3/pkg/releaseutil"
	admission "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestOnlyAppServiceWritesApplicationCredentials(t *testing.T) {
	const policyName = "olares-application-credentials"
	raw, err := os.ReadFile("../../../../build/base-package/wizard/config/settings/templates/application-credentials-admission.yaml")
	require.NoError(t, err)
	var objects []client.Object
	for _, doc := range releaseutil.SplitManifests(string(raw)) {
		obj, _, err := scheme.Codecs.UniversalDeserializer().Decode([]byte(doc), nil, nil)
		require.NoError(t, err)
		switch v := obj.(type) {
		case *admission.ValidatingAdmissionPolicy:
			require.Equal(t, policyName, v.Name)
			require.Equal(t, ptr.To(admission.Fail), v.Spec.FailurePolicy)
		case *admission.ValidatingAdmissionPolicyBinding:
			require.Equal(t, policyName, v.Spec.PolicyName)
			require.Equal(t, []admission.ValidationAction{admission.Deny}, v.Spec.ValidationActions)
		}
		objects = append(objects, obj.(client.Object))
	}
	require.Len(t, objects, 2)

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}
	env := envtest.Environment{
		UseExistingCluster: ptr.To(false),
		CRDInstallOptions: envtest.CRDInstallOptions{
			Paths:              []string{"../../.olares/config/cluster/crds/app.bytetrade.io_applications.yaml"},
			ErrorIfPathMissing: true,
		},
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	require.NoError(t, app.AddToScheme(scheme.Scheme))
	admin, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	kind := admission.SchemeGroupVersion.WithKind("ValidatingAdmissionPolicy")
	if _, err = admin.RESTMapper().RESTMapping(kind.GroupKind(), kind.Version); meta.IsNoMatchError(err) {
		t.Skip("requires admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy")
	}
	require.NoError(t, err)
	for _, obj := range objects {
		require.NoError(t, admin.Create(ctx, obj))
	}
	owner := rest.CopyConfig(cfg)
	owner.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:os-framework:app-service", Groups: []string{"system:masters"}}
	appService, err := client.New(owner, client.Options{})
	require.NoError(t, err)

	newApp := func(name string, credentials *app.CredentialAccess) *app.Application {
		a := &app.Application{ObjectMeta: metav1.ObjectMeta{Name: name + "-alice-" + name}}
		a.Spec.Name, a.Spec.Namespace, a.Spec.Owner, a.Spec.Appid = name, name+"-alice", "alice", name
		a.Spec.Credentials = credentials
		return a
	}
	access := &app.CredentialAccess{ServiceAccount: "player", Owner: "alice", Requests: []app.CredentialRequest{{
		Name: "video", Kind: "cookie", Sites: []string{"youtube.com"}, Reason: map[string]string{"en-US": "Download"},
	}}}
	denied := func(err error) bool {
		return apierrors.IsForbidden(err) && strings.Contains(err.Error(), policyName)
	}
	require.Eventually(t, func() bool {
		return denied(admin.Create(ctx, newApp("probe", access), client.DryRunAll))
	}, 10*time.Second, 100*time.Millisecond)

	plain := newApp("plain", nil)
	require.NoError(t, admin.Create(ctx, plain))
	plain.Spec.Icon = "changed"
	require.NoError(t, admin.Update(ctx, plain))
	plain.Spec.Credentials = access
	require.True(t, denied(admin.Update(ctx, plain)), "add")

	player := newApp("player", access)
	require.NoError(t, appService.Create(ctx, player))
	player.Spec.Settings = map[string]string{"policy": "{}"}
	require.NoError(t, admin.Update(ctx, player), "unrelated settings stay writable")
	for name, change := range map[string]func(*app.Application){
		"remove":  func(a *app.Application) { a.Spec.Credentials = nil },
		"site":    func(a *app.Application) { a.Spec.Credentials.Requests[0].Sites = []string{"x.com"} },
		"account": func(a *app.Application) { a.Spec.Credentials.ServiceAccount = "other" },
		"owner":   func(a *app.Application) { a.Spec.Credentials.Owner = "bob" },
		"shared":  func(a *app.Application) { a.Spec.Credentials.Shared = true },
	} {
		next := player.DeepCopy()
		change(next)
		require.True(t, denied(admin.Update(ctx, next)), name)
	}
	player.Spec.Credentials = nil
	require.NoError(t, appService.Update(ctx, player))
}
