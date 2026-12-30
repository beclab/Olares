package routecontrol

import (
	"context"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	PrivatePrefix = "private-entry-"
	managerPin    = access.Group + "/manager"
	namespacePin  = access.Group + "/namespace-uid"
	ownerPin      = access.Group + "/owner-uid"
	grantPin      = access.Group + "/grant-uid"
	keysPin       = access.Group + "/keys-uid"
	authPin       = access.Group + "/auth-uid"
)

// PrepareShared runs before the first chart or credential creates the namespace.
// The installer owns enrollment. Neither a namespace label nor an SRR opts in.
func PrepareShared(ctx context.Context, config *rest.Config, cfg *appcfg.ApplicationConfig) error {
	pin := types.UID(os.Getenv("TRAFFIC_ENTRY_UID"))
	if pin == "" || cfg == nil || !cfg.IsShared() {
		return nil
	}
	sc := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{scheme.AddToScheme, app.AddToScheme, iam.AddToScheme} {
		if err := add(sc); err != nil {
			return err
		}
	}
	c, err := client.New(config, client.Options{Scheme: sc})
	if err != nil {
		return err
	}
	return installShared(ctx, c, cfg, pin, types.UID(os.Getenv(privateKeyEnv)))
}

func installShared(ctx context.Context, c client.Client, cfg *appcfg.ApplicationConfig, pin, keys types.UID) error {
	name, owner := cfg.Namespace, cfg.OwnerName
	if !applicationNamespace(name) || name != cfg.AppName+"-shared" || cfg.AppName == "" || len(validation.IsDNS1123Label(name)) > 0 ||
		owner == "" || pin == "" || keys == "" {
		return errPrivateRelease
	}
	var control core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: entryControl}, &control); err != nil {
		return err
	}
	if control.UID != pin || control.DeletionTimestamp != nil {
		return errPrivateRelease
	}
	base, err := entryOwner(ctx, c, owner)
	if err != nil || base.CreatorUID != "" || base.Zone == "" {
		return errPrivateRelease
	}
	var tenant core.ConfigMap
	if err = c.Get(ctx, client.ObjectKey{Namespace: entryControl, Name: "entry-user-space-" + owner}, &tenant); err != nil {
		return err
	}
	if tenant.UID == "" || tenant.DeletionTimestamp != nil || tenant.Annotations[installationKey] != string(pin) ||
		tenant.Annotations[ownerPin] != string(base.OwnerUID) {
		return errPrivateRelease
	}
	desired := mesh.NewReleaseNamespace(name, cfg.AppName, owner, string(pin))
	labels := desired.Labels
	var ns core.Namespace
	err = c.Get(ctx, client.ObjectKey{Name: name}, &ns)
	create := apierrors.IsNotFound(err)
	if err != nil && !create {
		return err
	}
	// Resolve the original manager before creating any receiver resources.
	var manager app.ApplicationManager
	if err = c.Get(ctx, client.ObjectKey{Name: app.AppResourceName(cfg.AppName, name)}, &manager); err != nil {
		return err
	}
	if manager.UID == "" || manager.DeletionTimestamp != nil || manager.Spec.AppOwner != owner || manager.Spec.AppNamespace != name ||
		manager.Spec.AppName != cfg.AppName || manager.Spec.Type != app.App {
		return errPrivateRelease
	}
	if create {
		ns = *desired.DeepCopy()
		ns.Annotations[managerPin] = string(manager.UID)
		if err = c.Create(ctx, &ns); err != nil {
			return err
		}
	} else if len(cfg.Envs) > 0 && ns.Annotations[managerPin] == "" {
		err = bindSharedManager(ctx, c, &ns, labels, pin, manager.UID)
		if err != nil {
			return err
		}
	}
	if !validSharedNamespace(&ns, labels, pin, manager.UID) {
		return errPrivateRelease
	}
	if len(cfg.Entrances) == 0 {
		return nil
	}
	if live, _, e := privateManager(ctx, c, &ns); e != nil || live.UID != manager.UID {
		return errPrivateRelease
	}
	auth, err := readyReceiver(ctx, c, authNamespace, authBackend, 9091)
	if err != nil {
		return err
	}
	if err := provisionPrivate(ctx, c, &ns, &manager, base.OwnerUID, auth, keys, pin); err != nil {
		return err
	}
	return publishSharedEntry(ctx, c, &ns, labels, pin, manager.UID)
}

// AppEnv created this namespace before the manager existed. Only
// complete its original identity, never adopt an unmarked namespace.
func bindSharedManager(ctx context.Context, c client.Client, ns *core.Namespace, labels map[string]string, pin, manager types.UID) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var live core.Namespace
		if err := c.Get(ctx, client.ObjectKeyFromObject(ns), &live); err != nil {
			return err
		}
		if live.UID != ns.UID || live.Status.Phase != core.NamespaceActive {
			return errPrivateRelease
		}
		if live.Annotations[managerPin] != string(manager) {
			if !validSharedNamespace(&live, labels, pin, "") || live.Labels[entryNamespaceLabel] == "true" {
				return errPrivateRelease
			}
			live.Annotations[managerPin] = string(manager)
			if err := c.Update(ctx, &live); err != nil {
				return err
			}
		}
		*ns = live
		return nil
	})
}

func validSharedNamespace(ns *core.Namespace, labels map[string]string, pin, manager types.UID) bool {
	for k, v := range labels {
		if ns.Labels[k] != v {
			return false
		}
	}
	return ns.UID != "" && ns.DeletionTimestamp == nil && ns.Annotations[sharedInstall] == string(pin) &&
		ns.Annotations[managerPin] == string(manager) && ns.Annotations[mesh.LinkerdInjectAnnotation] == mesh.LinkerdInjectEnabled &&
		ns.Annotations[mesh.NativeSidecarAnnotation] == "true"
}

// Namespace and network controllers label newly created namespaces in
// parallel. Retry only the final publication, never the Helm installation.
func publishSharedEntry(ctx context.Context, c client.Client, ns *core.Namespace, labels map[string]string, pin, manager types.UID) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var live core.Namespace
		if err := c.Get(ctx, client.ObjectKeyFromObject(ns), &live); err != nil {
			return err
		}
		if live.UID != ns.UID || live.Status.Phase != core.NamespaceActive || !validSharedNamespace(&live, labels, pin, manager) {
			return errPrivateRelease
		}
		if live.Labels[entryNamespaceLabel] == "true" {
			return nil
		}
		live.Labels[entryNamespaceLabel] = "true"
		return c.Update(ctx, &live)
	})
}

// Provision entry access independently of the namespace network plan.
// Owner references reclaim grants and bindings on manager deletion.
func provisionPrivate(ctx context.Context, c client.Client, ns *core.Namespace, m *app.ApplicationManager, owner, auth, keys, pin types.UID) error {
	ref := meta.OwnerReference{APIVersion: "app.bytetrade.io/v1alpha1", Kind: "ApplicationManager", Name: m.Name, UID: m.UID}
	annotations := map[string]string{sharedInstall: string(pin), managerPin: string(m.UID), namespacePin: string(ns.UID), ownerPin: string(owner), authPin: string(auth), keysPin: string(keys)}
	obj := func(space, name string) meta.ObjectMeta {
		return meta.ObjectMeta{Namespace: space, Name: name, OwnerReferences: []meta.OwnerReference{ref}, Annotations: maps.Clone(annotations)}
	}
	grant := new(unstructured.Unstructured)
	grant.SetGroupVersionKind(referenceGrantGVK)
	grant.SetNamespace(authNamespace)
	grant.SetName("entry-auth-" + ns.Name)
	grant.SetOwnerReferences([]meta.OwnerReference{ref})
	grant.SetAnnotations(maps.Clone(annotations))
	grant.Object["spec"] = entryGrantSpec(ns.Name)
	if err := ensurePrivateObject(ctx, c, grant); err != nil {
		return err
	}
	if grant.GetUID() == "" {
		return errPrivateRelease
	}
	annotations[grantPin] = string(grant.GetUID())
	name := PrivatePrefix + ns.Name
	if err := bindPrivateRole(ctx, c, obj(ns.Name, "olares-mesh-observer"), nil); err != nil {
		return err
	}
	if err := bindPrivateRole(ctx, c, obj(ns.Name, "olares-shared-listener"), nil); err != nil {
		return err
	}
	if err := bindPrivateRole(ctx, c, obj(authNamespace, name), []rbac.PolicyRule{{
		APIGroups: []string{gatewayGVK.Group}, Resources: []string{"referencegrants"},
		ResourceNames: []string{grant.GetName()}, Verbs: []string{"get"},
	}}); err != nil {
		return err
	}
	if err := bindPrivateRole(ctx, c, obj(entryControl, name), []rbac.PolicyRule{{
		APIGroups: []string{""}, Resources: []string{"configmaps"},
		ResourceNames: []string{name}, Verbs: []string{"update"},
	}}); err != nil {
		return err
	}
	return ensurePrivateObject(ctx, c, &core.ConfigMap{ObjectMeta: obj(entryControl, name)})
}

func bindPrivateRole(ctx context.Context, c client.Client, id meta.ObjectMeta, rules []rbac.PolicyRule) error {
	ref := rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: id.Name}
	if rules != nil {
		ref.Kind = "Role"
		if err := ensurePrivateObject(ctx, c, &rbac.Role{ObjectMeta: *id.DeepCopy(), Rules: rules}); err != nil {
			return err
		}
	}
	return ensurePrivateObject(ctx, c, &rbac.RoleBinding{ObjectMeta: id, RoleRef: ref, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: entryControl, Name: network.Executor}}})
}

// Only retry objects whose exact generation and authorization match.
func ensurePrivateObject(ctx context.Context, c client.Client, want client.Object) error {
	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		return reconcilePrivateObject(ctx, c, want)
	})
}

func reconcilePrivateObject(ctx context.Context, c client.Client, want client.Object) error {
	live := want.DeepCopyObject().(client.Object)
	err := c.Get(ctx, client.ObjectKeyFromObject(want), live)
	if apierrors.IsNotFound(err) {
		if err := c.Create(ctx, live); err != nil {
			return err
		}
		want.SetUID(live.GetUID())
		return nil
	}
	if err != nil {
		return err
	}
	conflict := fmt.Errorf("foreign shared registration %s", want.GetName())
	// Failed installs remove the workload namespace but retain the manager.
	// Only its cross-namespace objects may follow a new namespace UID. All
	// other pins, owner references, rules and subjects must still match.
	pins := want.GetAnnotations()
	current := live.GetAnnotations()
	// Ordinary entries bind the same auth service without a Shared receiver.
	ordinary := want.GetObjectKind().GroupVersionKind() == referenceGrantGVK && want.GetNamespace() == authNamespace &&
		pins[installationKey] != "" && pins[managerPin] != "" && pins[ownerPin] != "" && pins[authPin] != ""
	rebind := (pins[keysPin] != "" || ordinary) && pins[namespacePin] != "" && current[namespacePin] != "" &&
		current[namespacePin] != pins[namespacePin] && (want.GetNamespace() == authNamespace || want.GetNamespace() == entryControl)
	if rebind {
		current = maps.Clone(current)
		current[namespacePin] = pins[namespacePin]
	}
	if live.GetUID() == "" || live.GetDeletionTimestamp() != nil ||
		!reflect.DeepEqual(live.GetOwnerReferences(), want.GetOwnerReferences()) ||
		!maps.Equal(current, pins) {
		return conflict
	}
	switch o := want.(type) {
	case *rbac.Role:
		if !reflect.DeepEqual(o.Rules, live.(*rbac.Role).Rules) {
			return conflict
		}
	case *rbac.RoleBinding:
		b := live.(*rbac.RoleBinding)
		if o.RoleRef != b.RoleRef || !slices.Equal(o.Subjects, b.Subjects) {
			return conflict
		}
	case *unstructured.Unstructured:
		if !reflect.DeepEqual(o.Object["spec"], live.(*unstructured.Unstructured).Object["spec"]) {
			return conflict
		}
	case *core.ConfigMap:
		if rebind {
			// Listener approvals are valid only for the previous namespace.
			cm := live.(*core.ConfigMap)
			cm.Data, cm.BinaryData = nil, nil
		}
	default:
		return conflict
	}
	if rebind {
		// A delayed retry for a retired namespace must not roll back a newer grant.
		name := strings.TrimPrefix(want.GetName(), PrivatePrefix)
		if want.GetObjectKind().GroupVersionKind() == referenceGrantGVK {
			name = strings.TrimPrefix(want.GetName(), "entry-auth-")
		}
		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
			return err
		}
		if string(ns.UID) != pins[namespacePin] || ns.DeletionTimestamp != nil {
			return conflict
		}
		live.SetAnnotations(current)
		if err := c.Update(ctx, live); err != nil {
			return err
		}
	}
	want.SetUID(live.GetUID())
	return nil
}
