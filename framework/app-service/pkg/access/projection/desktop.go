package projection

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const DesktopReadPath = "/app-service/v1/systemenvs"
const BFLListPath = "/app-service/v1/tenant/apps"

type systemRead struct {
	policy, set, application, account, path string
}

func DesktopOwner(ctx context.Context, reader client.Reader, pin types.UID, peer string, now time.Time) string {
	return (systemRead{"desktop-read-system-envs", "app-service-api-v1", "olares-app", "system-frontend", DesktopReadPath}).owner(ctx, reader, pin, peer, now)
}

func BFLOwner(ctx context.Context, reader client.Reader, pin types.UID, peer string, now time.Time) string {
	return (systemRead{"bfl-list-own-apps", "bfl-app-list-v1", "bfl", "bytetrade-controller", BFLListPath}).owner(ctx, reader, pin, peer, now)
}

// owner resolves a verified mesh identity, never an HTTP user claim.
// Check the exact caller included in the observed generation. An aggregate
// count cannot establish membership when one tenant becomes unavailable.
func (read systemRead) owner(ctx context.Context, reader client.Reader, pin types.UID, peer string, now time.Time) string {
	return read.authorize(ctx, reader, pin, peer, now, func(matches []access.HTTPMatch) bool {
		return slices.Equal(matches, []access.HTTPMatch{{Method: "GET", Path: read.path}})
	})
}

// DesktopOperationOwner checks this tenant's publication and a specific
// operation. A grant for a different path on the same listener is insufficient.
func DesktopOperationOwner(ctx context.Context, reader client.Reader, pin types.UID, peer, method, path string, now time.Time) string {
	read := systemRead{policy: "desktop-operations", set: "desktop-operations-v1", application: "olares-app", account: "system-frontend"}
	return read.authorize(ctx, reader, pin, peer, now, func(matches []access.HTTPMatch) bool {
		for _, match := range matches {
			if match.Method != method {
				continue
			}
			switch match.PathType {
			case "":
				if match.Path == path {
					return true
				}
			case "RegularExpression":
				if ok, err := regexp.MatchString(match.Path, path); err == nil && ok {
					return true
				}
			}
		}
		return false
	})
}

func (read systemRead) authorize(ctx context.Context, reader client.Reader, pin types.UID, peer string, now time.Time, allowed func([]access.HTTPMatch) bool) string {
	if reader == nil || pin == "" || now.IsZero() {
		return ""
	}
	var control, ns core.Namespace
	if reader.Get(ctx, client.ObjectKey{Name: access.Namespace}, &control) != nil {
		return ""
	}
	fences, _, err := access.Scope(&control, pin)
	if err != nil {
		return ""
	}
	name := strings.TrimSuffix(strings.TrimPrefix(peer, read.account+"."), ".serviceaccount.identity.os-mesh.cluster.local")
	owner := strings.TrimPrefix(name, "user-space-")
	if name != "user-space-"+owner || len(validation.IsDNS1123Label(owner)) != 0 || peer != read.account+"."+name+".serviceaccount.identity.os-mesh.cluster.local" {
		return ""
	}
	var sa core.ServiceAccount
	if reader.Get(ctx, client.ObjectKey{Name: name}, &ns) != nil || ns.UID == "" || ns.UID != fences[name].UID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
		reader.Get(ctx, client.ObjectKey{Namespace: name, Name: read.account}, &sa) != nil || sa.UID == "" || sa.DeletionTimestamp != nil {
		return ""
	}
	live := func(kind, key string) *unstructured.Unstructured {
		o := &unstructured.Unstructured{}
		o.SetAPIVersion(access.Group + "/" + access.Version)
		o.SetKind(kind)
		if reader.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: key}, o) != nil {
			return nil
		}
		return o
	}
	set, policy := live("AppCapabilitySet", read.set), live("AppAccessPolicy", read.policy)
	target, err := access.PublishedReceiver(set)
	if err != nil || !access.Published(policy) || target.Namespace != "os-framework" || target.Service != "app-service" || target.Account != "app-service-runtime" || target.PortName != "api" || target.Port != 6755 || target.TargetPort != 6755 || !fences[target.Namespace].Mesh || target.NamespaceUID != fences[target.Namespace].UID {
		return ""
	}
	ref, _, _ := unstructured.NestedString(policy.Object, "status", "publication", "targetUID")
	phase, _, _ := unstructured.NestedString(policy.Object, "status", "phase")
	observed, _, _ := unstructured.NestedInt64(policy.Object, "status", "observedGeneration")
	count, _, _ := unstructured.NestedInt64(policy.Object, "status", "matchedInstances")
	ids, _, _ := unstructured.NestedStringMap(policy.Object, "status", "identities")
	until, _, _ := unstructured.NestedString(policy.Object, "status", "validUntil")
	expiry, err := time.Parse(time.RFC3339, until)
	if err != nil || !now.Before(expiry) || ref != string(set.GetUID()) || phase != "Applied" || observed <= 0 || observed != policy.GetGeneration() || count != int64(len(ids)) || ids[name] == "" {
		return ""
	}
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(access.Applications.GroupVersion().WithKind("Application"))
	i := access.Instance{Namespace: name, NamespaceType: "UserSpace", NamespaceUID: ns.UID, Account: read.account, AccountUID: sa.UID, Application: read.application, Owner: owner}
	err = reader.Get(ctx, client.ObjectKey{Name: appapi.AppResourceName(read.application, name)}, app)
	if apierrors.IsNotFound(err) && read.application == "bfl" {
		var launcher apps.StatefulSet
		if reader.Get(ctx, client.ObjectKey{Namespace: name, Name: "bfl"}, &launcher) != nil || !access.LauncherOwned(launcher.ObjectMeta, owner) ||
			launcher.Spec.Template.Spec.ServiceAccountName != read.account || launcher.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
			return ""
		}
		i.InstallationUID, i.WorkloadUID = launcher.UID, launcher.UID
	} else {
		if err != nil || app.GetDeletionTimestamp() != nil {
			return ""
		}
		user, _, _ := unstructured.NestedString(app.Object, "spec", "owner")
		appNS, _, _ := unstructured.NestedString(app.Object, "spec", "namespace")
		appName, _, _ := unstructured.NestedString(app.Object, "spec", "name")
		sys, _, _ := unstructured.NestedBool(app.Object, "spec", "isSysApp")
		if app.GetAnnotations()[access.AccountKey] != string(sa.UID) || !sys || user != owner || appName != read.application || appNS != name {
			return ""
		}
		i.InstallationUID, i.WorkloadUID = app.GetUID(), types.UID(app.GetAnnotations()[access.WorkloadKey])
	}
	if ids[name] != callerDigest(i) {
		return ""
	}
	release := access.SystemRelease{Set: set, Policy: policy}
	matches, callers, err := release.SystemScope(set, policy, map[types.UID]access.Instance{i.InstallationUID: i}, []access.Instance{i})
	if err != nil || len(callers) != 1 || !allowed(matches) {
		return ""
	}
	return owner
}
