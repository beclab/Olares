package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/routecontrol"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The existing admission process owns the bootstrap. Keep the executor
// unprivileged: it cannot enroll namespaces, alter RBAC or publish arbitrary system grants.
func (wh *Webhook) SyncAccess(ctx context.Context, c client.Client) {
	uid := types.UID(os.Getenv("TRAFFIC_GUARD_UID"))
	wh.runEntryQueue(ctx, os.Getenv("TRAFFIC_ENTRY_UID") == string(uid) && uid != "", func(source string) error {
		timeout := 25 * time.Second
		if source != "" {
			timeout = 5 * time.Second
		}
		attempt, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		ca, err := os.ReadFile(wh.caPath())
		if err != nil {
			return err
		}
		return wh.syncAccess(attempt, c, ca, uid, source)
	})
}

const frameworkNS = "os-framework"

// Bind the executor to the same immutable artifact as the rollout. A
// container config hash, an unrelated repository or a stale Pod is invalid.
var serviceDigest = regexp.MustCompile("^(?:docker-pullable://)?(?:docker.io/)?(beclab/app-service@sha256:[a-f0-9]{64})$")

func executorImage(ctx context.Context, c client.Reader) (string, error) {
	var sts apps.StatefulSet
	if err := c.Get(ctx, client.ObjectKey{Namespace: frameworkNS, Name: "app-service"}, &sts); err != nil {
		return "", err
	}
	tpl := sts.Spec.Template
	if sts.UID == "" || sts.DeletionTimestamp != nil || tpl.Spec.ServiceAccountName != access.AppServiceAccount || tpl.Annotations["linkerd.io/inject"] != "enabled" {
		return "", fmt.Errorf("waiting for dedicated app-service identity")
	}
	for _, ctr := range tpl.Spec.Containers {
		if ctr.Name != "app-service" {
			continue
		}
		if m := serviceDigest.FindStringSubmatch(ctr.Image); m != nil {
			return m[1], nil
		}
		if !strings.HasPrefix(ctr.Image, "beclab/app-service:1.12.9-") {
			break
		}
		var pod core.Pod
		if err := c.Get(ctx, client.ObjectKey{Namespace: frameworkNS, Name: "app-service-0"}, &pod); err != nil {
			return "", err
		}
		if !metav1.IsControlledBy(&pod, &sts) || pod.DeletionTimestamp != nil || pod.Spec.ServiceAccountName != tpl.Spec.ServiceAccountName {
			break
		}
		for _, status := range pod.Status.ContainerStatuses {
			m := serviceDigest.FindStringSubmatch(status.ImageID)
			if status.Name == ctr.Name && strings.TrimPrefix(status.Image, "docker.io/") == ctr.Image && status.Ready && m != nil {
				return m[1], nil
			}
		}
	}
	return "", fmt.Errorf("waiting for a verifiable app-service digest")
}

func (wh *Webhook) syncAccess(ctx context.Context, c client.Client, ca []byte, uid types.UID, source string) error {
	if source != "" && (os.Getenv("TRAFFIC_ENTRY_UID") != string(uid) || !access.ApplicationNamespace(source)) {
		return fmt.Errorf("invalid incremental handoff")
	}
	var control core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control); err != nil {
		return err
	}
	scope, _, err := access.Scope(&control, uid)
	if err != nil || control.Labels[access.ManagedKey] != "true" || len(ca) == 0 {
		return fmt.Errorf("unmanaged access installation")
	}
	r := access.Registry{Client: wh.kubeClient, Dynamic: wh.allocationClient}
	// Restore a registration interrupted after a namespace update. Writer
	// identities and the installation UID must still match.
	if err = wh.registerAccess(ctx, ca, string(uid)); err != nil {
		return err
	}
	authority, err := r.Guarded(ctx, uid)
	if err != nil {
		return err
	}
	image, err := executorImage(ctx, c)
	if err != nil {
		if source != "" {
			return err
		}
		// Application credentials must be available during startup.
		return errors.Join(err, syncDependencies(ctx, c, uid))
	}
	// The independent Helm release owns this Deployment from bootstrap.
	// Never overwrite its readiness probe, installation UID or revision.
	var executor apps.Deployment
	if err = c.Get(ctx, client.ObjectKey{Name: access.Executor, Namespace: access.Namespace}, &executor); err != nil {
		return err
	}
	containers := executor.Spec.Template.Spec.Containers
	if executor.DeletionTimestamp != nil || executor.Annotations["access.olares.io/network-installation"] != string(uid) ||
		executor.Annotations["meta.helm.sh/release-name"] != "traffic-policy-controller" ||
		executor.Annotations["meta.helm.sh/release-namespace"] != access.Namespace ||
		executor.Status.ObservedGeneration != executor.Generation || executor.Status.ReadyReplicas != 1 ||
		ptr.Deref(executor.Spec.Replicas, 0) != 1 || executor.Spec.Strategy.Type != apps.RecreateDeploymentStrategyType ||
		executor.Spec.Template.Spec.ServiceAccountName != access.Executor || len(containers) != 1 ||
		containers[0].Name != "executor" || containers[0].Image != image ||
		!slices.Equal(containers[0].Command, []string{"/traffic-policy-controller"}) {
		return fmt.Errorf("waiting for the release traffic controller")
	}
	paused := make(map[string]bool)
	names := make(map[string]string, len(scope))
	if source == "" {
		names, err = managedSpaces(ctx, r, scope, uid, paused)
		if err != nil {
			return errors.Join(err, syncDependencies(ctx, c, uid))
		}
	} else {
		// Only the full audit discovers callers or retires namespace pins.
		for name, f := range scope {
			names[name] = fmt.Sprintf("%s/%t", f.UID, f.Mesh)
		}
	}
	var pending error
	before := maps.Clone(control.Annotations)
	if pin, enabled := os.LookupEnv("TRAFFIC_ENTRY_UID"); enabled {
		if pin != string(uid) {
			return fmt.Errorf("wrong Entry installation")
		}
		if err := syncSystemEntries(ctx, c, r, &control, names, source); err == routecontrol.ErrEntryPending {
			pending = err
		} else if receivers, ok := err.(routecontrol.PendingReceivers); ok && source != "" {
			pending = errors.Join(err, syncDependencyBindings(ctx, c, uid, receivers))
		} else if err != nil {
			if source != "" {
				return err
			}
			// Never commit a smaller scope alongside stale route owner UIDs.
			if control.Annotations[access.Group+"/entry-routes"] != "" {
				return errors.Join(err, syncDependencies(ctx, c, uid))
			}
			// Bootstrap credentials and independent tenant handoffs must still proceed
			// while the new gateway and its signer are being installed.
			klog.ErrorS(err, "Waiting for authenticated system entry")
		}
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	if control.Annotations == nil {
		control.Annotations = map[string]string{}
	}
	changed := !maps.Equal(before, control.Annotations) || control.Annotations[access.NamespacesKey] != string(raw)
	control.Annotations[access.NamespacesKey] = string(raw)
	next, _, err := access.Scope(&control, uid)
	if err != nil {
		return err
	}
	if source != "" && !changed {
		return pending
	}
	install := projection.Installation{DaemonNamespaces: authority.DaemonNamespaces()}
	for _, ns := range slices.Sorted(maps.Keys(next)) {
		f := next[ns]
		h := projection.Handoff{Name: ns, UID: f.UID, Exclusive: true, Release: string(uid)}
		install.Network = append(install.Network, h)
		if f.Mesh {
			install.Mesh = append(install.Mesh, projection.MeshHandoff{Handoff: h})
		}
	}
	perms, err := install.Permissions()
	if err != nil {
		return err
	}
	objects := []client.Object{&perms.Namespaces, &perms.Reader}
	for j := range perms.Roles {
		ns := perms.Roles[j].Namespace
		if paused[ns] || source != "" && scope[ns].UID == next[ns].UID && scope[ns].Mesh == next[ns].Mesh {
			continue
		}
		objects = append(objects, &perms.Roles[j], &perms.Bindings[j])
	}
	for _, obj := range objects {
		if err = ensureAccessObject(ctx, c, uid, obj); err != nil {
			return err
		}
	}
	if source == "" {
		if err = syncDependencies(ctx, c, uid); err != nil {
			return err
		}
	}
	if changed {
		if err = c.Update(ctx, &control); err != nil {
			return err
		}
		if err = wh.registerAccess(ctx, ca, string(uid)); err != nil {
			return err
		}
		if _, err = r.Guarded(ctx, uid); err != nil {
			return err
		}
	}
	if source != "" {
		return pending
	}
	for _, v := range containers[0].Env {
		if v.Name == "RELEASE_REVISION" && v.Value != "" {
			if err := r.RecordBuiltins(ctx, uid, v.Value); err != nil {
				return err
			}
			return checkHandoff(ctx, c, r, uid, v.Value)
		}
	}
	return nil
}

// Membership comes from platform-owned Applications and their real owner
// chains. Once enrolled a namespace survives application uninstall so that
// the executor can revoke grants. A recreated namespace never inherits it.
func managedSpaces(ctx context.Context, r access.Registry, scope map[string]access.Fence, uidOfControl types.UID, paused map[string]bool) (map[string]string, error) {
	const protected = "os-protected"
	candidates := map[string]bool{frameworkNS: true, protected: true}
	for ns, f := range scope {
		candidates[ns] = f.Mesh
	}
	apps, err := r.Dynamic.Resource(access.Applications).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	if apps.GetContinue() != "" || apps.GetResourceVersion() == "" {
		return nil, fmt.Errorf("incomplete application inventory")
	}
	sources := map[string][]map[string]string{}
	source := map[string]string{"namespaceType": "UserSpace", "application": "olares-app", "serviceAccount": "system-frontend"}
	for j := range apps.Items {
		o := &apps.Items[j]
		name, _, _ := unstructured.NestedString(o.Object, "spec", "name")
		ns, _, _ := unstructured.NestedString(o.Object, "spec", "namespace")
		if name == source["application"] && strings.HasPrefix(ns, "user-space-") && scope[ns].UID == "" {
			candidates[ns] = false
			sources[ns] = append(sources[ns], source)
		} else if account := o.GetAnnotations()[access.AccountNameKey]; account != "" && account != "default" && ns != "" && !strings.HasPrefix(ns, "os-") && !strings.HasPrefix(ns, "user-system-") && scope[ns].UID == "" {
			candidates[ns] = false
			sources[ns] = append(sources[ns], map[string]string{"namespace": ns, "application": name, "serviceAccount": account})
		}
	}
	// A new user can reach the wizard before the desktop Application is
	// published. Accept only the verified release-owned launcher in that gap.
	if os.Getenv("TRAFFIC_ENTRY_UID") == string(uidOfControl) && uidOfControl != "" {
		spaces, err := r.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: "bytetrade.io/ns-type=user-space"})
		if err != nil {
			return nil, err
		}
		if spaces.Continue != "" || spaces.ResourceVersion == "" {
			return nil, fmt.Errorf("incomplete launcher namespace inventory")
		}
		launcher := map[string]string{"namespaceType": "UserSpace", "application": "bfl", "serviceAccount": "bytetrade-controller"}
		for i := range spaces.Items {
			ns := &spaces.Items[i]
			if ns.DeletionTimestamp == nil && ns.Status.Phase == core.NamespaceActive && strings.HasPrefix(ns.Name, "user-space-") && scope[ns.Name].UID == "" {
				candidates[ns.Name] = false
				sources[ns.Name] = append(sources[ns.Name], launcher)
			}
		}
	}
	result := map[string]string{}
	for name, mesh := range candidates {
		pin := scope[name].UID
		tenant := strings.HasPrefix(name, "user-space-") || access.ApplicationNamespace(name)
		ns, err := r.Client.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		if name != frameworkNS && apierrors.IsNotFound(err) {
			continue
		}
		if err != nil && (!tenant || ctx.Err() != nil) {
			return nil, err
		}
		if err != nil || ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || pin != "" && pin != ns.UID {
			if !tenant {
				return nil, fmt.Errorf("unstable namespace %s", name)
			}
			// Retain the fence for deletion, but never recreate RBAC in
			// a draining namespace or transfer its pins to a replacement.
			if err != nil {
				klog.ErrorS(err, "Tenant namespace pending", "namespace", name)
			}
			paused[name] = true
			if pin != "" && (err != nil || ns.UID == "" || ns.UID == pin) {
				result[name] = fmt.Sprintf("%s/%t", pin, mesh)
			}
			continue
		}
		if name != frameworkNS && name != protected && scope[name].UID == "" {
			registered := false
			for _, src := range sources[name] {
				w, err := r.Source(ctx, name, ns.UID, src)
				if err != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					klog.ErrorS(err, "Source enrollment pending", "namespace", name)
					continue
				}
				if w.Instance.WorkloadUID != "" && ns.Labels["bytetrade.io/ns-owner"] == w.Instance.Owner && (src["namespaceType"] != "UserSpace" || ns.Labels["bytetrade.io/ns-type"] == "user-space") {
					registered = true
					break
				}
			}
			if !registered {
				continue
			}
		}
		if scope[name].UID == "" {
			if err := projection.CheckTransport(ctx, r, name, ns.UID, uidOfControl); err != nil {
				if name != frameworkNS {
					continue
				}
				return nil, err
			}
		}
		result[name] = fmt.Sprintf("%s/%t", ns.UID, mesh)
	}
	return result, nil
}

func ensureAccessObject(ctx context.Context, c client.Client, uid types.UID, want client.Object) error {
	if uid == "" {
		return fmt.Errorf("missing access installation UID")
	}
	want.SetAnnotations(map[string]string{access.InstallationKey: string(uid)})
	key := client.ObjectKeyFromObject(want)
	live := want.DeepCopyObject().(client.Object)
	// Never seed a read with the desired ownership or grants. An interrupted
	// bootstrap may have persisted a Role with no rules.
	live.SetAnnotations(nil)
	if role, ok := live.(*rbac.Role); ok {
		if key.Namespace == "" || key.Name != access.Executor+"-runtime" {
			return fmt.Errorf("unexpected runtime role %s", key)
		}
		role.Rules = nil
	}
	err := c.Get(ctx, key, live)
	if apierrors.IsNotFound(err) {
		role, ok := want.(*rbac.Role)
		if !ok {
			return c.Create(ctx, want)
		}
		// A collection POST has no resource name for the scoped escalate
		// check. Bootstrap without grants, then use the named update below.
		empty := role.DeepCopy()
		empty.Rules = nil
		if err := c.Create(ctx, empty); err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
		// A concurrent creator may have won. Verify the stored object before
		// granting anything and use its resourceVersion for the update.
		live = &rbac.Role{}
		err = c.Get(ctx, key, live)
	}
	if err != nil {
		return err
	}
	if live.GetAnnotations()[access.InstallationKey] != string(uid) || live.GetDeletionTimestamp() != nil || len(live.GetOwnerReferences()) != 0 {
		return fmt.Errorf("foreign access resource %s", want.GetName())
	}
	before := live.DeepCopyObject().(client.Object)
	switch o := live.(type) {
	case *rbac.Role:
		o.Rules = want.(*rbac.Role).Rules
	case *rbac.ClusterRole:
		if o.AggregationRule != nil {
			return fmt.Errorf("unexpected role aggregation")
		}
		o.Rules = want.(*rbac.ClusterRole).Rules
	case *rbac.RoleBinding:
		b := want.(*rbac.RoleBinding)
		if b.RoleRef != o.RoleRef {
			return fmt.Errorf("unexpected role reference")
		}
		o.Subjects = b.Subjects
	case *rbac.ClusterRoleBinding:
		b := want.(*rbac.ClusterRoleBinding)
		if b.RoleRef != o.RoleRef {
			return fmt.Errorf("unexpected cluster role reference")
		}
		o.Subjects = b.Subjects
	default:
		return fmt.Errorf("unknown access resource")
	}
	if reflect.DeepEqual(before, live) {
		return nil
	}
	return c.Update(ctx, live)
}

func syncSystemEntries(ctx context.Context, c client.Client, r access.Registry, control *core.Namespace, names map[string]string, source string) error {
	var gateway core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: "os-gateway"}, &gateway); err != nil {
		return err
	}
	if gateway.DeletionTimestamp != nil || gateway.Status.Phase != core.NamespaceActive || gateway.UID == "" {
		return fmt.Errorf("inactive gateway namespace")
	}
	if err := projection.CheckTransport(ctx, r, gateway.Name, gateway.UID, control.UID); err != nil {
		return err
	}
	if source != "" && !strings.HasPrefix(names[gateway.Name], string(gateway.UID)+"/") {
		return fmt.Errorf("waiting for gateway handoff")
	}
	if _, ok := names[gateway.Name]; !ok {
		names[gateway.Name] = string(gateway.UID) + "/false"
	}
	return routecontrol.SyncEntryNamespace(ctx, c, control, names, source)
}
