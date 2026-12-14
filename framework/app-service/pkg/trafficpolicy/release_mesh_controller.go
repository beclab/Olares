package trafficpolicy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/systemrules"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

const releaseMeshLabel = "traffic.olares.io/release-mesh"
const meshBindingUID = "traffic.olares.io/enrollment-uid"
const meshWriter = "olares-release-mesh-writer"

type releaseMeshReconciler struct {
	reader      client.Reader
	api         dynamic.Interface
	system      *systemrules.Catalog
	liveCatalog bool

	direct bool
}

// SetupWithManager starts the namespaced release enrollment controller.
func SetupWithManager(mgr ctrl.Manager, api dynamic.Interface) error {
	direct := os.Getenv("OLARES_TENANT_PROXY") == "retired"
	return ctrl.NewControllerManagedBy(mgr).Named("release-mesh").
		For(&rbac.RoleBinding{}).
		WithOptions(controller.Options{MaxConcurrentReconciles: 2}).
		WithEventFilter(predicate.NewPredicateFuncs(func(o client.Object) bool { return strings.HasPrefix(o.GetName(), "olares-mesh-") })).
		Complete(&releaseMeshReconciler{reader: mgr.GetAPIReader(), api: api, direct: direct, liveCatalog: true})
}

func (r *releaseMeshReconciler) nativeMode() bool {
	return r.direct || (r.system != nil && len(r.system.Receivers) > 0)
}

// Treat the binding as a namespaced delegation. Kubernetes checks bind rights
// when it is created or modified. A binding can never request a write outside
// its own namespace. Cross-namespace tenant grants follow the source Namespace UID.
var systemCatalog = rules.Derived(func() *systemrules.Catalog {
	c, err := systemrules.Decode(rules.Activation())
	if err != nil {
		panic(err)
	}
	return c
})

func (r *releaseMeshReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	if r.liveCatalog {
		instance := *r
		instance.system = systemCatalog()
		r = &instance
	}
	var b rbac.RoleBinding
	if err := r.reader.Get(ctx, req.NamespacedName, &b); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if b.DeletionTimestamp != nil {
		if r.nativeMode() && b.UID != "" && b.Namespace == "os-protected" && strings.HasPrefix(b.Name, "olares-mesh-infisical-") {
			return ctrl.Result{}, r.apply(ctx, &b, nil)
		}
		return ctrl.Result{}, nil
	}
	profile := b.Labels[releaseMeshLabel]
	source := b.Annotations["meta.helm.sh/release-namespace"]
	names := Templates(profile, source, b.Namespace)
	tenant, _ := strings.CutPrefix(source, "user-space-")
	release := b.Annotations["meta.helm.sh/release-name"]
	expected := "olares-mesh-" + profile
	if profile != "os-framework" {
		expected += "-" + tenant
	}
	subject := rbac.Subject{Kind: "ServiceAccount", Name: catalog.Owner, Namespace: "kube-system"}
	if b.UID == "" || b.Name != expected || b.Labels["app.kubernetes.io/managed-by"] != "Helm" ||
		b.RoleRef != (rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: meshWriter}) ||
		!slices.Equal(b.Subjects, []rbac.Subject{subject}) ||
		(release != profile && (profile == "os-framework" || release != profile+"-"+tenant)) {
		err := fmt.Errorf("invalid release mesh delegation %s", req.NamespacedName)
		if b.UID != "" && r.nativeMode() && (b.Namespace == "os-framework" || b.Namespace == "os-protected" && strings.HasPrefix(b.Name, "olares-mesh-infisical-")) {
			return ctrl.Result{}, errors.Join(err, r.withdrawGrants(ctx, &b))
		}
		return ctrl.Result{}, err
	}
	if len(names) == 0 {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, r.withdrawGrants(ctx, &b)
	}
	if profile != "os-framework" {
		if len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 {
			return ctrl.Result{}, fmt.Errorf("invalid mesh tenant %q", tenant)
		}
		if source != b.Namespace {
			var ns core.Namespace
			err := r.reader.Get(ctx, client.ObjectKey{Name: source}, &ns)
			if client.IgnoreNotFound(err) != nil {
				return ctrl.Result{}, err
			}
			if profile == "infisical" && r.nativeMode() && !catalog.LiveTenantSpace(&ns, tenant) {
				return ctrl.Result{RequeueAfter: 5 * time.Second}, r.apply(ctx, &b, nil)
			}
			if apierrors.IsNotFound(err) || len(b.OwnerReferences) != 1 || b.OwnerReferences[0].APIVersion != "v1" || b.OwnerReferences[0].Kind != "Namespace" ||
				b.OwnerReferences[0].Name != source || b.OwnerReferences[0].UID != ns.UID || ns.DeletionTimestamp != nil {
				return ctrl.Result{}, errors.Join(fmt.Errorf("source namespace identity changed for %s", req.NamespacedName), r.withdrawGrants(ctx, &b))
			}
		}
	}
	if profile == "infisical" && r.nativeMode() {
		if !slices.Contains(names, "provider-mesh") {
			return ctrl.Result{RequeueAfter: 30 * time.Second}, r.apply(ctx, &b, nil)
		}
		var desired []unstructured.Unstructured
		bound, err := r.desktopSecretsBound(ctx, &b, source, tenant)
		if bound {
			desired, err = r.desktopSecretsAccess(ctx, source, tenant)
			if err == nil {
				for _, operation := range []string{"space-account", "backup-password"} {
					desired = append(desired, frameworkmesh.IntegrationTenantGrant(tenant, operation)...)
				}
			}
		}
		return ctrl.Result{RequeueAfter: 5 * time.Second}, errors.Join(err, r.apply(ctx, &b, desired))
	}
	input := Inputs{Namespace: source, Tenant: tenant}
	var states []systemObservation
	var systemErr error
	native := r.nativeMode() && b.Namespace == "os-framework" && (profile == "launcher" || profile == "os-framework")
	if native {
		input.SystemRoutes, states, systemErr = r.systemRouteInputs(ctx, source, b.Namespace)
	}
	if profile == "systemserver" {
		if r.nativeMode() {
			return ctrl.Result{}, r.withdrawGrants(ctx, &b)
		}
		var receiver apps.Deployment
		err := r.reader.Get(ctx, client.ObjectKey{Namespace: b.Namespace, Name: "system-server"}, &receiver)
		if apierrors.IsNotFound(err) || (err == nil && receiver.DeletionTimestamp != nil) {
			// Helm can create the enrollment before the receiver, or replace it.
			return ctrl.Result{RequeueAfter: time.Second}, r.withdrawGrants(ctx, &b)
		}
		if err != nil {
			return ctrl.Result{}, err
		}
		input.ProviderCompatibility = compatibleProviderReceiver(&receiver)
		input.SystemRoutes, states, systemErr = r.systemRouteInputs(ctx, source, b.Namespace)
	}
	if slices.Contains(names, "nonce-mesh") || slices.Contains(names, "bfl-api-mtls") {
		var deploy apps.Deployment
		err := r.reader.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: "authelia-backend"}, &deploy)
		switch {
		case apierrors.IsNotFound(err):
			// Cold start can precede the Deployment. Only pre-authorize
			// the dedicated identity that the Auth chart will install.
			input.AutheliaAccount = "authelia-backend"
		case err != nil:
			return ctrl.Result{}, err
		default:
			if deploy.DeletionTimestamp != nil {
				return ctrl.Result{RequeueAfter: time.Second}, r.withdrawGrants(ctx, &b)
			}
			input.AutheliaAccount = deploy.Spec.Template.Spec.ServiceAccountName
		}
	}
	var desired []unstructured.Unstructured
	for _, name := range names {
		if name == "direct-activation" || (native && name == "bfl-vault-rpc-mtls") {
			if native {
				desired = append(desired, nativeActivationObjects(r.system.Routes, input.SystemRoutes, tenant, profile == "os-framework")...)
			}
			continue
		}
		if name == "infisical_mesh" && r.nativeMode() {
			desired = append(desired, frameworkmesh.InfisicalObjects(false)...)
			continue
		}
		objects, err := Objects(name, input)
		if err != nil {
			return ctrl.Result{}, errors.Join(err, r.withdrawGrants(ctx, &b))
		}
		for i := range objects {
			if objects[i].GetNamespace() != b.Namespace {
				return ctrl.Result{}, errors.Join(fmt.Errorf("mesh profile %s exceeds binding namespace", name), r.withdrawGrants(ctx, &b))
			}
		}
		desired = append(desired, objects...)
	}
	if err := r.apply(ctx, &b, desired); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.observeSystem(ctx, states); err != nil {
		return ctrl.Result{}, err
	}
	if systemErr != nil {
		ctrl.LoggerFrom(ctx).Error(systemErr, "Waiting for system grant dependencies")
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	if native || profile == "systemserver" {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
}

type releaseObjectKey struct{ kind, name string }

// Only the direct system-server entrypoint without the strict receiver flag
// can use the legacy Provider route. Unknown entrypoints stay restricted.
func compatibleProviderReceiver(deploy *apps.Deployment) bool {
	strictFlag := func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return name == "--provider-http-mesh-tenant"
	}
	for _, c := range deploy.Spec.Template.Spec.Containers {
		if c.Name == "system-server" && len(c.Command) > 0 && c.Command[0] == "/system-server" {
			return !slices.ContainsFunc(c.Command, strictFlag) && !slices.ContainsFunc(c.Args, strictFlag)
		}
	}
	return false
}

func (r *releaseMeshReconciler) apply(ctx context.Context, b *rbac.RoleBinding, desired []unstructured.Unstructured) error {
	wanted := map[releaseObjectKey]bool{}
	liveObjects := map[releaseObjectKey]*unstructured.Unstructured{}
	for i := range desired {
		o := &desired[i]
		wanted[releaseObjectKey{o.GetKind(), o.GetName()}] = true
	}
	owner := bindingOwner(b)
	for _, kind := range []string{"AuthorizationPolicy", "MeshTLSAuthentication", "HTTPRoute", "Server"} {
		if err := r.collect(ctx, b, kind, wanted, liveObjects); err != nil {
			return err
		}
	}
	for i := range desired {
		want := &desired[i]
		gvr, err := frameworkmesh.Resource(want.GetKind())
		if err != nil {
			return err
		}
		api := r.api.Resource(gvr).Namespace(b.Namespace)
		ls := want.GetLabels()
		if ls == nil {
			ls = map[string]string{}
		}
		ls[catalog.OwnerLabel] = catalog.Owner
		ls[meshBindingUID] = string(b.UID)
		want.SetLabels(ls)
		want.SetOwnerReferences([]meta.OwnerReference{owner})
		live := liveObjects[releaseObjectKey{want.GetKind(), want.GetName()}]
		switch {
		case live == nil:
			_, err = api.Create(ctx, want, meta.CreateOptions{})
		case live.GetDeletionTimestamp() != nil:
			return fmt.Errorf("unexpected owner of %s %s/%s", want.GetKind(), b.Namespace, want.GetName())
		case !apiequality.Semantic.DeepEqual(want.Object["spec"], live.Object["spec"]) || !maps.Equal(ls, live.GetLabels()):
			live.SetLabels(ls)
			live.Object["spec"] = want.Object["spec"]
			_, err = api.Update(ctx, live, meta.UpdateOptions{})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func bindingOwner(b *rbac.RoleBinding) meta.OwnerReference {
	return meta.OwnerReference{APIVersion: rbac.SchemeGroupVersion.String(), Kind: "RoleBinding", Name: b.Name, UID: b.UID}
}

// Preserve deny listeners on invalid enrollment or identity rotation. Grants
// are restored only after the release once again names a valid source.
func (r *releaseMeshReconciler) withdrawGrants(ctx context.Context, b *rbac.RoleBinding) error {
	if err := r.collect(ctx, b, "AuthorizationPolicy", nil, nil); err != nil {
		return err
	}
	gvr, err := frameworkmesh.Resource("Server")
	if err != nil {
		return err
	}
	api := r.api.Resource(gvr).Namespace(b.Namespace)
	list, err := api.List(ctx, meta.ListOptions{LabelSelector: labels.Set{meshBindingUID: string(b.UID)}.AsSelector().String()})
	if err != nil {
		return err
	}
	for i := range list.Items {
		o := &list.Items[i]
		if !ownsReleaseObject(o, bindingOwner(b)) {
			return fmt.Errorf("unexpected owner of Server %s/%s", b.Namespace, o.GetName())
		}
		mode, _, _ := unstructured.NestedString(o.Object, "spec", "accessPolicy")
		if mode != "deny" {
			if err = unstructured.SetNestedField(o.Object, "deny", "spec", "accessPolicy"); err != nil {
				return err
			}
			if _, err = api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
				return err
			}
		}
	}
	if r.system == nil {
		return nil
	}
	scope := b.Namespace
	switch {
	case b.Namespace == "os-framework" && b.Name == "olares-mesh-os-framework":
	case b.Namespace == "os-framework" && strings.HasPrefix(b.Name, "olares-mesh-launcher-"):
		tenant := strings.TrimPrefix(b.Name, "olares-mesh-launcher-")
		if len(tenant) > 51 || len(validation.IsDNS1123Label(tenant)) != 0 {
			return nil
		}
		scope = "user-space-" + tenant
	case b.Labels[releaseMeshLabel] != "systemserver":
		return nil
	}
	states, err := r.unresolvedSystem(ctx, scope, nil)
	if err != nil {
		return err
	}
	return r.observeSystem(ctx, states)
}

func (r *releaseMeshReconciler) collect(ctx context.Context, b *rbac.RoleBinding, kind string, wanted map[releaseObjectKey]bool, liveObjects map[releaseObjectKey]*unstructured.Unstructured) error {
	owner := bindingOwner(b)
	selector := labels.Set{meshBindingUID: string(b.UID)}.AsSelector().String()
	gvr, err := frameworkmesh.Resource(kind)
	if err != nil {
		return err
	}
	api := r.api.Resource(gvr).Namespace(b.Namespace)
	items, err := api.List(ctx, meta.ListOptions{LabelSelector: selector})
	if err != nil {
		return err
	}
	for i := range items.Items {
		o := &items.Items[i]
		key := releaseObjectKey{kind, o.GetName()}
		if !ownsReleaseObject(o, owner) {
			return fmt.Errorf("unexpected owner of %s %s/%s", kind, b.Namespace, o.GetName())
		}
		if wanted[key] {
			liveObjects[key] = o
			continue
		}
		uid, rv := o.GetUID(), o.GetResourceVersion()
		if err := api.Delete(ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

func ownsReleaseObject(o *unstructured.Unstructured, owner meta.OwnerReference) bool {
	refs := o.GetOwnerReferences()
	return len(refs) == 1 && refs[0] == owner && o.GetLabels()[meshBindingUID] == string(owner.UID) && o.GetLabels()[catalog.OwnerLabel] == catalog.Owner && o.GetAnnotations()["meta.helm.sh/release-name"] == ""
}
