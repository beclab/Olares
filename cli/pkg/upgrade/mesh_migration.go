package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/beclab/Olares/cli/pkg/terminus"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/beclab/api/manifest"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	Namespace    = terminus.Namespace
	framework    = "os-framework"
	installation = "access.olares.io/network-installation"
	scope        = "access.olares.io/network-uid"
	ownerUID     = "access.olares.io/owner-uid"
	namespaceUID = "access.olares.io/namespace-uid"
	managedBy    = "app.kubernetes.io/managed-by"
)

var users = schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}

type meshMigration struct {
	uid, owner         types.UID
	tenants, workloads map[string]types.UID
	userSpace, image   string
	replicas           []ReplicaPin
	upgrade            bool
}

// The migration journal contains identities only. A restart never enrolls a
// replacement credential. NetworkPolicy migration belongs to the controller.
func (r *meshMigration) InventoryUpgrade(ctx context.Context, k kubernetes.Interface) error {
	if r.uid == "" || r.userSpace == "" {
		return fmt.Errorf("missing upgrade identity")
	}
	configs := k.CoreV1().ConfigMaps(Namespace)
	pins, err := InventoryReplicas(ctx, k)
	if err != nil {
		return err
	}
	const name = "upgrade-caller-keys"
	log, err := configs.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		var data []byte
		data, err = json.Marshal(pins)
		if err != nil {
			return err
		}
		_, err = configs.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: Namespace, Annotations: map[string]string{installation: string(r.uid)}}, Data: map[string]string{"replicas": string(data)}}, meta.CreateOptions{})
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
		log, err = configs.Get(ctx, name, meta.GetOptions{})
	}
	if err != nil {
		return err
	}
	if log.Annotations[installation] != string(r.uid) || log.DeletionTimestamp != nil || json.Unmarshal([]byte(log.Data["replicas"]), &r.replicas) != nil {
		return fmt.Errorf("invalid credential inventory")
	}
	for _, p := range pins {
		if !slices.Contains(r.replicas, p) {
			return fmt.Errorf("caller credential changed during upgrade")
		}
	}
	for _, p := range r.replicas {
		if err := verifyReplicaGuard(ctx, k, p.Namespace); err != nil {
			return err
		}
	}
	r.upgrade = true
	return nil
}

func (r *meshMigration) FinishUpgrade(ctx context.Context, k kubernetes.Interface) error {
	if !r.upgrade || r.uid == "" {
		return fmt.Errorf("upgrade was not prepared")
	}
	// Check the new writer before removing any legacy credentials. A failed
	// upgrade can retry using the same pinned namespace generations.
	for _, name := range slices.Sorted(maps.Keys(r.workloads)) {
		uid := r.workloads[name]
		if err := r.Wait(ctx, k, name, uid); err != nil {
			return fmt.Errorf("verify traffic takeover in %s: %w", name, err)
		}
	}
	for _, pin := range r.replicas {
		control, e := k.CoreV1().Namespaces().Get(ctx, Namespace, meta.GetOptions{})
		if e != nil {
			return e
		}
		if control.UID != r.uid || control.DeletionTimestamp != nil {
			return fmt.Errorf("upgrade context changed")
		}
		sts, e := k.AppsV1().StatefulSets(framework).Get(ctx, "app-service", meta.GetOptions{})
		if e != nil {
			return e
		}
		if sts.DeletionTimestamp != nil || sts.Status.ObservedGeneration != sts.Generation || sts.Status.CurrentRevision == "" || sts.Status.CurrentRevision != sts.Status.UpdateRevision || sts.Status.Replicas < 1 || sts.Status.Replicas != sts.Status.ReadyReplicas || sts.Status.Replicas != sts.Status.UpdatedReplicas ||
			!slices.ContainsFunc(sts.Spec.Template.Spec.Containers, func(c core.Container) bool { return c.Name == "app-service" && c.Image == r.image }) {
			return fmt.Errorf("legacy credential writer may still be running")
		}
		if e = RemoveReplica(ctx, k, pin); e != nil {
			return e
		}
	}
	live, err := InventoryReplicas(ctx, k)
	if err != nil {
		return err
	}
	if len(live) != 0 {
		return fmt.Errorf("caller key inventory not empty")
	}
	return nil
}

// Read both namespace generations and the reference in the control namespace.
// This operation never patches a tenant UID onto a shared namespace.
func BindUpgradeTenant(ctx context.Context, c client.Reader, name string, uid types.UID, bfl *apps.StatefulSet) error {
	return bindUpgradeTenant(ctx, c, name, uid, bfl, &core.ConfigMap{})
}

// Use the same verified receipt for both the tenant and its required routes.
func bindUpgradeTenant(ctx context.Context, c client.Reader, name string, uid types.UID, bfl *apps.StatefulSet, receipt *core.ConfigMap) error {
	if uid == "" || len(validation.IsDNS1123Label(name)) != 0 || bfl == nil || bfl.UID == "" || bfl.DeletionTimestamp != nil || bfl.Name != "bfl" || bfl.Namespace != "user-space-"+name || bfl.Annotations["username"] != name || bfl.Annotations["meta.helm.sh/release-name"] != "launcher-"+name || bfl.Annotations["meta.helm.sh/release-namespace"] != bfl.Namespace {
		return fmt.Errorf("unverified tenant launcher")
	}
	var account unstructured.Unstructured
	account.SetGroupVersionKind(users.GroupVersion().WithKind("User"))
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &account); err != nil {
		return err
	}
	if account.GetUID() != uid || account.GetDeletionTimestamp() != nil {
		return fmt.Errorf("tenant was replaced")
	}
	var control core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: Namespace}, &control); err != nil {
		return err
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: Namespace, Name: "entry-" + bfl.Namespace}, receipt); err != nil {
		return err
	}
	if control.UID == "" || control.DeletionTimestamp != nil || receipt.UID == "" || receipt.DeletionTimestamp != nil || receipt.Annotations[installation] != string(control.UID) || receipt.Annotations[ownerUID] != string(uid) {
		return fmt.Errorf("unverified tenant enrollment")
	}
	for n, kind := range map[string]string{bfl.Namespace: "user-space", "user-system-" + name: "user-internal"} {
		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: n}, &ns); err != nil {
			return err
		}
		if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels["bytetrade.io/ns-owner"] != name || ns.Labels["bytetrade.io/ns-type"] != kind ||
			n == bfl.Namespace && (ns.Annotations[installation] != string(control.UID) || receipt.Annotations[namespaceUID] != string(ns.UID)) {
			return fmt.Errorf("unverified namespace %s", n)
		}
	}
	return nil
}

func WaitForTenantUpgrade(ctx context.Context, c client.Reader, user string, uid types.UID) error {
	return wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		return tenantUpgradeReady(ctx, c, user, uid)
	})
}

func tenantUpgradeReady(ctx context.Context, c client.Reader, user string, uid types.UID) (bool, error) {
	ns := "user-space-" + user
	var bfl apps.StatefulSet
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: "bfl"}, &bfl); err != nil {
		return false, err
	}
	var receipt core.ConfigMap
	if err := bindUpgradeTenant(ctx, c, user, uid, &bfl, &receipt); err != nil {
		return false, err
	}
	if bfl.Generation < 1 || bfl.Status.ObservedGeneration != bfl.Generation || bfl.Status.ReadyReplicas == 0 || bfl.Status.ReadyReplicas != bfl.Status.Replicas || bfl.Status.UpdatedReplicas != bfl.Status.Replicas {
		return false, nil
	}
	required := receipt.Data["required-entries"]
	if required == "" {
		return false, nil
	}
	for _, name := range strings.Split(required, ",") {
		if len(validation.IsDNS1123Label(name)) != 0 {
			return false, fmt.Errorf("invalid entry requirement")
		}
		var reg unstructured.Unstructured
		reg.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.olares.io", Version: "v1alpha1", Kind: "SharedRouteRegistry"})
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &reg); err != nil {
			return false, client.IgnoreNotFound(err)
		}
		if !entryCurrent(&reg, &receipt, uid) {
			return false, nil
		}
	}
	return true, nil
}

func entryCurrent(o *unstructured.Unstructured, receipt *core.ConfigMap, uid types.UID) bool {
	var b struct {
		OwnerUID, NamespaceUID, ServiceUID types.UID
		Generation                         int64
	}
	gen, _, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
	route, _, _ := unstructured.NestedString(o.Object, "status", "httpRouteName")
	if o.GetUID() == "" || o.GetDeletionTimestamp() != nil || gen < 1 || gen != o.GetGeneration() || route != o.GetName() || receipt.Data["registry."+route] != string(o.GetUID()) || json.Unmarshal([]byte(receipt.Data[string(o.GetUID())]), &b) != nil || b.OwnerUID != uid || string(b.NamespaceUID) != receipt.Annotations[namespaceUID] || b.NamespaceUID == "" || b.ServiceUID == "" || b.Generation != gen {
		return false
	}
	reason := "Reconciled"
	if route == "sys-desktop" {
		reason = "DesktopEntryAuthorizationReady"
	}
	conditions, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	for _, raw := range conditions {
		cond, _ := raw.(map[string]any)
		if cond["type"] == "Ready" {
			return cond["status"] == "True" && cond["reason"] == reason && cond["observedGeneration"] == gen
		}
	}
	return false
}

// Use the same tenant list as the upgrade pipeline. Do not extend trust to
// namespaces discovered by label, or silently skip an unverified launcher.
func (r *meshMigration) VerifyUpgradeTenants(ctx context.Context, k kubernetes.Interface, d dynamic.Interface, usersByName map[string]types.UID) error {
	found := map[string]types.UID{}
	workloads := map[string]types.UID{}
	for name, uid := range usersByName {
		ns := "user-space-" + name
		if uid == "" || name == "" || len(validation.IsDNS1123Label("user-system-"+name)) != 0 {
			return fmt.Errorf("invalid upgrade identity")
		}
		u, e := d.Resource(users).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return e
		}
		if u.GetUID() != uid || u.GetDeletionTimestamp() != nil {
			return fmt.Errorf("tenant changed before handoff")
		}
		bfl, e := k.AppsV1().StatefulSets(ns).Get(ctx, "bfl", meta.GetOptions{})
		if e != nil {
			return e
		}
		if bfl.DeletionTimestamp != nil || bfl.UID == "" || bfl.Annotations["username"] != name || bfl.Annotations["meta.helm.sh/release-name"] != "launcher-"+name || bfl.Annotations["meta.helm.sh/release-namespace"] != ns {
			return fmt.Errorf("untrusted launcher for %s", name)
		}
		// Do not redeclare a live runtime grant in the Helm release or
		// introduce a duplicate source into the protected network plan.
		if ns != r.userSpace {
			space, err := k.CoreV1().Namespaces().Get(ctx, ns, meta.GetOptions{})
			if err != nil {
				return err
			}
			if space.Annotations[runtimeTenant] != "" {
				if err = r.verifyRuntimeSpace(ctx, k, space, uid); err != nil {
					return err
				}
				workloads[ns] = space.UID
				continue
			}
		}
		found[ns] = uid
	}
	if found[r.userSpace] != r.owner || r.owner == "" {
		return fmt.Errorf("missing administrator")
	}
	// Only pin namespaces backed by a known tenant and a registered workload.
	// The installer verifies completion; the runtime controller is the writer.
	spaces, err := k.CoreV1().Namespaces().List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	if spaces.Continue != "" || spaces.RemainingItemCount != nil && *spaces.RemainingItemCount != 0 {
		return fmt.Errorf("incomplete upgrade namespace inventory")
	}
	managers := d.Resource(schema.GroupVersionResource{Group: "app.bytetrade.io", Version: "v1alpha1", Resource: "applicationmanagers"})
	// Only legacy namespaces need a reverse lookup. Never infer an app from
	// the namespace name alone or scan the manager list once per namespace.
	var historical map[string][]*unstructured.Unstructured
	for i := range spaces.Items {
		ns := &spaces.Items[i]
		if ns.DeletionTimestamp != nil || ns.UID == "" {
			continue
		}
		owner := ns.Labels["bytetrade.io/ns-owner"]
		if usersByName[owner] != "" && ns.Name == "user-system-"+owner && ns.Labels["bytetrade.io/ns-type"] == "user-internal" {
			if creator, ok := ns.Annotations["kubesphere.io/creator"]; ok && (creator == "" || creator == owner) {
				workloads[ns.Name] = ns.UID
			}
			continue
		}
		name, installer := ns.Labels["applications.app.bytetrade.io/name"], ns.Labels["applications.app.bytetrade.io/install_user"]
		if strings.HasPrefix(ns.Name, "os-") || strings.HasPrefix(ns.Name, "user-") ||
			strings.HasPrefix(ns.Name, "kube-") || strings.HasPrefix(ns.Name, "kubesphere-") || ns.Name == "default" || ns.Name == "kubekey-system" {
			continue
		}
		legacy := name == "" || installer == ""
		if legacy {
			if usersByName[owner] == "" && ns.Labels["kubesphere.io/workspace"] != "system-workspace" {
				continue
			}
			if historical == nil {
				items, e := managers.List(ctx, meta.ListOptions{})
				if e != nil {
					return e
				}
				if items.GetContinue() != "" || items.GetRemainingItemCount() != nil && *items.GetRemainingItemCount() > 0 {
					return fmt.Errorf("partial application manager inventory")
				}
				historical = map[string][]*unstructured.Unstructured{}
				for i := range items.Items {
					item := &items.Items[i]
					if item.GetDeletionTimestamp() != nil {
						continue
					}
					space, _, _ := unstructured.NestedString(item.Object, "spec", "appNamespace")
					if space == "" {
						continue
					}
					historical[space] = append(historical[space], item)
				}
			}
			// A shared system namespace may have many managers. Resolve
			// ambiguity only for the legacy namespace being enrolled.
			candidates := historical[ns.Name]
			if len(candidates) == 0 {
				continue
			}
			if len(candidates) != 1 {
				return fmt.Errorf("ambiguous application identity in %s", ns.Name)
			}
			h := candidates[0]
			appName, _, _ := unstructured.NestedString(h.Object, "spec", "appName")
			user, _, _ := unstructured.NestedString(h.Object, "spec", "appOwner")
			if appName == "" || usersByName[user] == "" || name != "" && name != appName || installer != "" && installer != user || owner != "" && owner != user || h.GetName() != app.AppResourceName(appName, ns.Name) {
				return fmt.Errorf("ambiguous legacy application in %s", ns.Name)
			}
			name, installer = appName, user
		}
		if usersByName[installer] == "" {
			continue
		}
		primary := ns.Name
		m, err := managers.Get(ctx, app.AppResourceName(name, primary), meta.GetOptions{})
		if apierrors.IsNotFound(err) && primary != name+"-"+installer {
			primary = name + "-" + installer
			m, err = managers.Get(ctx, app.AppResourceName(name, primary), meta.GetOptions{})
		}
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if m.GetDeletionTimestamp() != nil {
			continue
		}
		field := func(key string) string { v, _, _ := unstructured.NestedString(m.Object, "spec", key); return v }
		if primary != ns.Name {
			var cfg struct{ SubCharts []manifest.Chart }
			shared := ns.Labels["bytetrade.io/ns-shared"] == "true"
			suffix := "-" + installer
			if shared {
				suffix = "-shared"
			}
			if json.Unmarshal([]byte(field("config")), &cfg) != nil || !slices.ContainsFunc(cfg.SubCharts, func(ch manifest.Chart) bool {
				return ch.Name != "" && ch.Shared == shared && ch.Name+suffix == ns.Name
			}) {
				continue
			}
		}
		if m.GetUID() == "" || legacy && m.GetUID() != historical[ns.Name][0].GetUID() || field("appName") != name || field("appNamespace") != primary || field("appOwner") != installer || owner != "" && owner != installer {
			return fmt.Errorf("application identity changed in %s", ns.Name)
		}
		if pin := ns.Annotations[installation]; pin != "" && (pin != string(r.uid) || ns.Labels[scope] != string(ns.UID)) {
			return fmt.Errorf("application identity changed in %s", ns.Name)
		}
		if legacy {
			// V1 and V3 used workload labels rather than a namespace installation
			// stamp. A registered manager and its installed Application must agree.
			applications := d.Resource(schema.GroupVersionResource{Group: "app.bytetrade.io", Version: "v1alpha1", Resource: "applications"})
			installed, e := applications.Get(ctx, m.GetName(), meta.GetOptions{})
			if e != nil {
				return fmt.Errorf("verify legacy application in %s: %w", ns.Name, e)
			}
			matches := func(k, v string) bool {
				actual, _, _ := unstructured.NestedString(installed.Object, "spec", k)
				return actual == v
			}
			if installed.GetUID() == "" || installed.GetDeletionTimestamp() != nil || !matches("owner", installer) || !matches("namespace", ns.Name) || !matches("name", name) {
				return fmt.Errorf("legacy workload does not match manager in %s", ns.Name)
			}
			ns.Labels["applications.app.bytetrade.io/name"] = name
			ns.Labels["applications.app.bytetrade.io/install_user"] = installer
			if _, err = k.CoreV1().Namespaces().Update(ctx, ns, meta.UpdateOptions{}); err != nil {
				return err
			}
		}
		workloads[ns.Name] = ns.UID
	}
	r.workloads = workloads
	r.tenants = found
	return nil
}

const runtimeTenant = "access.olares.io/runtime-tenant"

func (r *meshMigration) verifyRuntimeSpace(ctx context.Context, k kubernetes.Interface, space *core.Namespace, owner types.UID) error {
	if r.uid == "" || owner == "" || space.UID == "" || space.DeletionTimestamp != nil || space.Status.Phase != core.NamespaceActive ||
		space.Annotations[runtimeTenant] != string(r.uid) || space.Annotations[installation] != string(r.uid) || space.Annotations[ownerUID] != string(owner) ||
		space.Labels[scope] != string(space.UID) || space.Name != "user-space-"+space.Labels["bytetrade.io/ns-owner"] || space.Labels["gateway.olares.io/entry-enabled"] != "true" {
		return fmt.Errorf("runtime tenant changed: %s", space.Name)
	}
	ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: space.Name, UID: space.UID}
	for _, prefix := range []string{"network-", "entry-"} {
		record, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, prefix+space.Name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if record.UID == "" || record.DeletionTimestamp != nil || record.Annotations[installation] != string(r.uid) || record.Annotations[ownerUID] != string(owner) ||
			len(record.OwnerReferences) != 1 || record.OwnerReferences[0] != ref ||
			prefix == "entry-" && record.Annotations[namespaceUID] != string(space.UID) ||
			prefix == "network-" && record.Labels[runtimeTenant] != string(r.uid) {
			return fmt.Errorf("unverified runtime registration: %s", record.Name)
		}
	}
	return nil
}

func (r *meshMigration) Wait(ctx context.Context, k kubernetes.Interface, name string, uid types.UID) error {
	err := wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		ns, err := k.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		// New app-service enrollments may still be waiting for the tenant
		// receipt. Never wait through a namespace replacement or a foreign pin.
		if r.workloads[name] == uid && uid != "" && ns.UID == uid && ns.DeletionTimestamp == nil && ns.Labels[scope] == "" && ns.Annotations[installation] == "" {
			return false, nil
		}
		if ns.UID != uid || ns.DeletionTimestamp != nil || ns.Labels[scope] != string(uid) || ns.Annotations[installation] != string(r.uid) {
			return false, errors.New("enrollment replaced")
		}
		cm, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, "network-"+name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if cm.DeletionTimestamp != nil || cm.Annotations[installation] != string(r.uid) || cm.UID == "" || cm.ResourceVersion == "" {
			return false, errors.New("network inventory replaced")
		}
		if r.workloads[name] == uid && ns.Annotations[runtimeTenant] == "" {
			const workloadKey = "access.olares.io/workload-uid"
			ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: name, UID: uid}
			if cm.Labels[workloadKey] == "" || cm.Labels[workloadKey] != cm.Annotations[workloadKey] || len(cm.OwnerReferences) != 1 || cm.OwnerReferences[0] != ref {
				return false, errors.New("unverified workload inventory")
			}
		}
		// Only the upgrade cutover needs to prove that no old writer's
		// grants survived. Do not interpret service names, selectors or ports.
		list, err := k.NetworkingV1().NetworkPolicies(name).List(ctx, meta.ListOptions{})
		if err != nil {
			return false, err
		}
		if len(list.Items) == 0 || list.Continue != "" || list.RemainingItemCount != nil && *list.RemainingItemCount != 0 {
			return false, nil
		}
		revision := string(cm.UID) + "/" + cm.ResourceVersion
		isolated := false
		for i := range list.Items {
			item := &list.Items[i]
			if item.DeletionTimestamp != nil || item.Labels[scope] != string(uid) || item.Labels[managedBy] != terminus.Name || item.Annotations[installation] != string(r.uid) || item.Annotations["access.olares.io/network-revision"] != revision || item.Annotations["access.olares.io/network-count"] != strconv.Itoa(len(list.Items)) {
				return false, nil
			}
			isolated = isolated || item.Name == "others-np"
		}
		return isolated, nil
	})
	if err != nil {
		return fmt.Errorf("traffic isolation incomplete in %s: %w", name, err)
	}
	return nil
}
