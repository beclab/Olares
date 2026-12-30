package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const workloadKey = "access.olares.io/workload-uid"

var errRetired = errors.New("workload identity retired")

func gone(err error) bool { return apierrors.IsNotFound(err) || errors.Is(err, errRetired) }

// Bind the IAM user to the installation and its current user-space namespace.
// The initial Helm tenant has an entry receipt but no runtime network record.
func registeredTenant(ctx context.Context, c client.Reader, owner string, pin types.UID) (*iam.User, types.UID, error) {
	var u iam.User
	if err := c.Get(ctx, client.ObjectKey{Name: owner}, &u); err != nil {
		return nil, "", err
	}
	var receipt core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: Control, Name: "entry-user-space-" + owner}, &receipt); err != nil {
		return nil, "", err
	}
	if pin == "" || u.UID == "" || u.DeletionTimestamp != nil || receipt.UID == "" || receipt.DeletionTimestamp != nil ||
		receipt.Annotations[Installation] != string(pin) || receipt.Annotations[TenantUID] != string(u.UID) {
		return nil, "", fmt.Errorf("%w: unverified workload tenant", errRetired)
	}
	var space core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: "user-space-" + owner}, &space); err != nil {
		return nil, "", err
	}
	if space.UID == "" || space.DeletionTimestamp != nil || space.Labels[security.NamespaceOwnerLabel] != owner ||
		space.Annotations[Installation] != string(pin) || space.Labels[network.ScopeLabel] != string(space.UID) ||
		receipt.Annotations["access.olares.io/namespace-uid"] != string(space.UID) {
		return nil, "", fmt.Errorf("%w: workload tenant namespace changed", errRetired)
	}
	return &u, space.UID, nil
}

// A name or namespace label alone cannot authorize a takeover. Resolve the
// current IAM user and, for applications, the exact ApplicationManager.
func workloadIdentity(ctx context.Context, c client.Reader, ns *core.Namespace, pin types.UID, scope *network.WorkloadScope) (types.UID, error) {
	owner := ns.Labels[security.NamespaceOwnerLabel]
	u, _, err := registeredTenant(ctx, c, owner, pin)
	if err != nil {
		return "", err
	}
	if ns.Name == "user-system-"+owner && ns.Labels[security.NamespaceTypeLabel] == security.Internal {
		if uid, ok := ns.Annotations[TenantUID]; ok && uid != string(u.UID) {
			return "", fmt.Errorf("%w: user system owner changed", errRetired)
		}
		if creator, ok := ns.Annotations["kubesphere.io/creator"]; !ok || creator != "" && creator != owner {
			return "", fmt.Errorf("%w: missing user system registration", errRetired)
		}
		return u.UID, nil
	}
	name := ns.Labels[constants.ApplicationNameLabel]
	if !mesh.ReleaseNamespace(ns.Name) || name == "" || ns.Labels[constants.ApplicationInstallUserLabel] != owner {
		return "", fmt.Errorf("%w: invalid application namespace", errRetired)
	}
	var m app.ApplicationManager
	primary := ns.Name
	err = c.Get(ctx, client.ObjectKey{Name: app.AppResourceName(name, primary)}, &m)
	if apierrors.IsNotFound(err) && primary != name+"-"+owner {
		// A v2 subchart is registered by the main application's manager.
		primary = name + "-" + owner
		err = c.Get(ctx, client.ObjectKey{Name: app.AppResourceName(name, primary)}, &m)
	}
	if err != nil {
		return "", err
	}
	if m.UID == "" || m.DeletionTimestamp != nil || m.Spec.AppName != name || m.Spec.AppNamespace != primary || m.Spec.AppOwner != owner {
		return "", fmt.Errorf("%w: unverified application manager", errRetired)
	}
	if primary != ns.Name {
		var cfg appcfg.ApplicationConfig
		if err := appcfg.GetAppConfig(&m, &cfg); err != nil {
			return "", err
		}
		shared := ns.Labels[security.NamespaceSharedLabel] == "true"
		if !slices.ContainsFunc(cfg.SubCharts, func(ch appcfg.Chart) bool {
			return ch.Name != "" && ch.Shared == shared && appcfg.ChartNamespace(&ch, owner) == ns.Name
		}) {
			return "", fmt.Errorf("%w: unregistered application subchart", errRetired)
		}
		if scope != nil && shared {
			scope.SharedChart = true
			scope.References = append([]string{name}, cfg.AppScope.AppRef...)
		}
	}
	return m.UID, nil
}

// EnrollWorkload runs after owner reconciliation. Publish only identity
// references, never NetworkPolicy specs supplied by a chart or application.
func EnrollWorkload(ctx context.Context, c client.Client, ns *core.Namespace, pin types.UID) error {
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || pin == "" {
		return errors.New("inactive workload namespace")
	}
	owner := ns.Labels[security.NamespaceOwnerLabel]
	if owner == "" && mesh.ReleaseNamespace(ns.Name) && ns.Labels[constants.ApplicationNameLabel] != "" {
		owner = ns.Labels[constants.ApplicationInstallUserLabel]
		if owner != "" {
			ns = ns.DeepCopy()
			ns.Labels[security.NamespaceOwnerLabel] = owner
		}
	}
	if owner == "" || !(ns.Name == "user-system-"+owner || mesh.ReleaseNamespace(ns.Name) && ns.Labels[constants.ApplicationNameLabel] != "" && ns.Labels[constants.ApplicationInstallUserLabel] == owner) {
		return nil
	}
	bound := ns.Annotations[Installation] != "" || ns.Labels[network.ScopeLabel] != ""
	if bound && (ns.Annotations[Installation] != string(pin) || ns.Labels[network.ScopeLabel] != string(ns.UID)) {
		return errors.New("workload enrollment changed")
	}
	var control core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: Control}, &control); err != nil {
		return err
	}
	if control.UID != pin || control.DeletionTimestamp != nil {
		return errors.New("traffic installation changed")
	}
	id, err := workloadIdentity(ctx, c, ns, pin, nil)
	if err != nil {
		return err
	}
	const role = "olares-network-writer"
	annotations := map[string]string{Installation: string(pin), "access.olares.io/namespace-uid": string(ns.UID), workloadKey: string(id)}
	ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}
	metaFor := func(space, name string) meta.ObjectMeta {
		return meta.ObjectMeta{Name: name, Namespace: space, Annotations: maps.Clone(annotations), OwnerReferences: []meta.OwnerReference{ref}}
	}
	binding := rbac.RoleBinding{ObjectMeta: metaFor(ns.Name, role), RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: network.Executor, Namespace: Control}}}
	matches := func(o meta.Object) bool {
		a := maps.Clone(o.GetAnnotations())
		if a[workloadKey] == "" {
			return false
		}
		a[workloadKey] = string(id)
		return o.GetDeletionTimestamp() == nil && slices.Equal(o.GetOwnerReferences(), []meta.OwnerReference{ref}) && maps.Equal(a, annotations)
	}
	var current rbac.RoleBinding
	if err := c.Get(ctx, client.ObjectKeyFromObject(&binding), &current); apierrors.IsNotFound(err) {
		if err = c.Create(ctx, &binding); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !matches(&current) || current.RoleRef != binding.RoleRef || !slices.Equal(current.Subjects, binding.Subjects) {
		return errors.New("workload binding changed")
	} else if current.Annotations[workloadKey] != string(id) {
		current.Annotations = annotations
		if err = c.Update(ctx, &current); err != nil {
			return err
		}
	}
	data, err := json.Marshal(Inventory{UID: ns.UID, Owner: owner, State: network.Complete, Workload: id})
	if err != nil {
		return err
	}
	cm := core.ConfigMap{ObjectMeta: metaFor(Control, prefix+ns.Name), Data: map[string]string{"inventory": string(data)}}
	cm.Labels = map[string]string{workloadKey: string(id)}
	var existing core.ConfigMap
	if err := c.Get(ctx, client.ObjectKeyFromObject(&cm), &existing); apierrors.IsNotFound(err) {
		if err = c.Create(ctx, &cm); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		prior := existing.Labels[workloadKey]
		expected, _ := json.Marshal(Inventory{UID: ns.UID, Owner: owner, State: network.Complete, Workload: types.UID(prior)})
		if !matches(&existing) || existing.Annotations[workloadKey] != prior ||
			len(existing.Data) != 1 || existing.Data["inventory"] != string(expected) || len(existing.BinaryData) != 0 {
			return errors.New("workload plan changed")
		}
		if prior != string(id) {
			existing.Labels[workloadKey] = string(id)
			existing.Annotations = annotations
			existing.Data = cm.Data
			if err = c.Update(ctx, &existing); err != nil {
				return err
			}
		}
	}
	if bound {
		if ns.Name == "user-system-"+owner && ns.Annotations[TenantUID] == "" {
			return mesh.BindTenantCleanup(ctx, c, ns, owner, string(pin))
		}
		return nil
	}
	if ns.Annotations == nil {
		ns.Annotations = map[string]string{}
	}
	ns.Annotations[Installation] = string(pin)
	ns.Labels[network.ScopeLabel] = string(ns.UID)
	return c.Update(ctx, ns)
}

func (c *Controller) workload(ctx context.Context, cm *core.ConfigMap, in *network.Inputs, id types.UID) error {
	ns := in.Target.Namespace
	ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: ns.Name, UID: ns.UID}
	if c.reader == nil || len(cm.OwnerReferences) != 1 || cm.OwnerReferences[0] != ref || cm.Annotations[workloadKey] != string(id) || in.Target.Owner == "" || ns.Labels[security.NamespaceOwnerLabel] != in.Target.Owner {
		return errors.New("unverified workload plan")
	}
	in.Workload = &network.WorkloadScope{}
	live, err := workloadIdentity(ctx, c.reader, ns, c.Installation, in.Workload)
	if err != nil {
		return err
	}
	if live != id {
		return errRetired
	}
	name := ns.Labels[constants.ApplicationNameLabel]
	if in.Workload.SharedChart || name == "" || strings.HasPrefix(ns.Name, "user-system-") || ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue {
		return nil
	}
	var a app.Application
	if err := c.reader.Get(ctx, client.ObjectKey{Name: app.AppResourceName(name, ns.Name)}, &a); err != nil {
		return client.IgnoreNotFound(err)
	}
	if a.DeletionTimestamp != nil || a.UID == "" || a.Spec.Owner != in.Target.Owner || a.Spec.Name != name || a.Spec.Namespace != ns.Name {
		return fmt.Errorf("%w: invalid installed application", errRetired)
	}
	in.Workload.References = strings.Split(a.Spec.Settings["clusterAppRef"], ",")
	for _, entrance := range a.Spec.Entrances {
		if entrance.Host == "" || entrance.Port < 1 || entrance.Port > 65535 {
			continue
		}
		var svc core.Service
		if err := c.reader.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: entrance.Host}, &svc); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		if svc.UID != "" && svc.DeletionTimestamp == nil && svc.Labels["app.kubernetes.io/managed-by"] == "Helm" &&
			svc.Annotations["meta.helm.sh/release-name"] == name && svc.Annotations["meta.helm.sh/release-namespace"] == ns.Name &&
			svc.Spec.Type == core.ServiceTypeClusterIP && svc.Spec.ClusterIP != core.ClusterIPNone && !svc.Spec.PublishNotReadyAddresses &&
			len(svc.Spec.ExternalIPs) == 0 && len(svc.Spec.Selector) > 0 && slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool { return p.Protocol == core.ProtocolTCP && p.Port == int32(entrance.Port) }) {
			in.Workload.Entrances = append(in.Workload.Entrances, svc.Spec.Selector)
		}
	}
	return nil
}
