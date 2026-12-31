package controller

import (
	"context"
	"errors"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The mesh may use an existing enrollment, never create one from a capability.
// A retired instance must lose its grants. An incomplete read must be retried.
func (c *Controller) receiver(ctx context.Context, ns *core.Namespace) (bool, error) {
	name, owner := ns.Name, ns.Labels[security.NamespaceOwnerLabel]
	if name == Control || ns.Status.Phase != core.NamespaceActive || ns.DeletionTimestamp != nil ||
		ns.UID == "" || ns.Labels[network.ScopeLabel] != string(ns.UID) || c.Installation == "" || ns.Annotations[Installation] != string(c.Installation) {
		return false, errors.New("unverified receiver namespace")
	}
	if uid := c.release.namespaces[name]; uid != "" && uid != ns.UID {
		return false, errors.New("receiver release changed")
	}
	if slices.Contains(platforms, name) {
		return c.release.namespaces[name] == ns.UID && owner == "" && (name == "os-protected" || network.SystemPeer(ns)), nil
	}
	if name == "os-gpu" {
		inv, err := c.gpu(ctx)
		return inv.UID == ns.UID && owner == "", err
	}
	if owner == "" {
		return false, nil
	}
	if name == "user-space-"+owner {
		_, uid, err := registeredTenant(ctx, c.reader, owner, c.Installation)
		if gone(err) {
			return false, nil
		}
		return uid == ns.UID && ns.Labels[entryEnabled] == "true" && (c.release.namespaces[name] == uid || ns.Annotations[RuntimeTenant] == string(c.Installation)), err
	}
	var cm core.ConfigMap
	if err := c.Live.Get(ctx, client.ObjectKey{Namespace: Control, Name: prefix + name}, &cm); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	inv, err := parse(&cm)
	if err != nil {
		return false, err
	}
	if inv.State != network.Complete || inv.UID != ns.UID || inv.Owner != owner || inv.Workload == "" ||
		cm.Annotations[Installation] != string(c.Installation) || cm.Annotations[workloadKey] != string(inv.Workload) || len(cm.OwnerReferences) != 1 ||
		cm.OwnerReferences[0].Kind != "Namespace" || cm.OwnerReferences[0].Name != name || cm.OwnerReferences[0].UID != ns.UID {
		return false, nil
	}
	uid, err := workloadIdentity(ctx, c.reader, ns, c.Installation, nil)
	if gone(err) {
		return false, nil
	}
	if err != nil || uid != inv.Workload {
		return false, err
	}
	if name == "user-system-"+owner {
		return true, nil
	}
	var a app.Application
	appName := ns.Labels[constants.ApplicationNameLabel]
	if err = c.reader.Get(ctx, client.ObjectKey{Name: app.AppResourceName(appName, name)}, &a); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return a.UID != "" && a.DeletionTimestamp == nil && a.Spec.Owner == owner && a.Spec.Namespace == name && a.Spec.Name == appName, nil
}
