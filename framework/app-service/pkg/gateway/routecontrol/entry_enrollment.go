package routecontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// EnrollSystem runs in TPC. Receipt writes are restricted to the named
// installer-owned ConfigMap. The route reconciler only consumes receipts.
func EnrollSystem(ctx context.Context, c client.Client, ns *core.Namespace, installation types.UID, owner string) error {
	if ns.UID == "" || ns.Name != "user-space-"+owner || installation == "" || ns.Annotations[installationKey] != string(installation) || ns.Labels[entryNamespaceLabel] != "true" || ns.DeletionTimestamp != nil {
		return fmt.Errorf("unverified entry namespace")
	}
	var cm core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: entryControl, Name: "entry-" + ns.Name}, &cm); err != nil {
		return err
	}
	base, user, err := entryOwnerState(ctx, c, owner)
	if err != nil {
		return err
	}
	if cm.UID == "" || cm.DeletionTimestamp != nil || cm.Annotations[installationKey] != string(installation) || cm.Annotations["access.olares.io/namespace-uid"] != string(ns.UID) || cm.Annotations["access.olares.io/owner-uid"] != string(base.OwnerUID) {
		return fmt.Errorf("entry enrollment replaced")
	}
	if base.Zone == "" {
		if _, ok := cm.Data["required-entries"]; ok {
			delete(cm.Data, "required-entries")
			return c.Update(ctx, &cm)
		}
		return nil
	}
	base.NamespaceUID = ns.UID
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	// Publish requirements even before the corresponding registry exists.
	// Missing routes must never make an incomplete upgrade look ready.
	var required []string
	changes := false
	for _, name := range slices.Sorted(maps.Keys(systems)) {
		if name == wizardEntry && base.CreatorUID == "" && user.Annotations["bytetrade.io/wizard-status"] == "completed" || base.CreatorUID != "" && name != wizardEntry {
			continue
		}
		if systems[name].required || base.CreatorUID != "" {
			required = append(required, name)
		}
		var r srr.SharedRouteRegistry
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: name}, &r); err != nil {
			if client.IgnoreNotFound(err) != nil {
				return err
			}
			continue
		}
		if r.UID == "" || r.Annotations[entrySeed] != string(ns.UID) || r.DeletionTimestamp != nil {
			continue
		}
		if _, issued := cm.Data[string(r.UID)]; issued {
			continue
		}
		// Never transfer an approval to a new registry of the same name.
		if cm.Data["registry."+name] != "" {
			continue
		}
		binding, err := systemBinding(ctx, c, base, &r, installation)
		if err != nil {
			continue
		}
		raw, err := json.Marshal(binding)
		if err != nil {
			return err
		}
		cm.Data["registry."+name] = string(r.UID)
		cm.Data[string(r.UID)] = string(raw)
		changes = true
	}
	if names := strings.Join(required, ","); cm.Data["required-entries"] != names {
		cm.Data["required-entries"] = names
		changes = true
	}
	if changes {
		return c.Update(ctx, &cm)
	}
	return nil
}

func systemBinding(ctx context.Context, c client.Reader, b EntryBinding, r *srr.SharedRouteRegistry, installation types.UID) (EntryBinding, error) {
	b.Generation = r.Generation
	target := systems[r.Name]
	var err error
	b.ServiceUID, err = readyReceiver(ctx, c, r.Namespace, target.service, target.port)
	if err != nil {
		return b, err
	}
	if r.Name != "sys-auth" && r.Name != wizardEntry {
		grant := new(unstructured.Unstructured)
		grant.SetGroupVersionKind(referenceGrantGVK)
		if err = c.Get(ctx, client.ObjectKey{Namespace: authNamespace, Name: "entry-auth-" + r.Namespace}, grant); err != nil {
			return b, err
		}
		if grant.GetAnnotations()[installationKey] != string(installation) {
			return b, fmt.Errorf("untrusted entry grant")
		}
		b.GrantUID = grant.GetUID()
		if err = verifyEntryGrant(ctx, c, r.Namespace, b.GrantUID); err != nil {
			return b, err
		}
		b.AuthUID, err = readyReceiver(ctx, c, authNamespace, authBackend, 9091)
		if err != nil {
			return b, err
		}
	}
	switch r.Name {
	case "sys-desktop", "sys-market", "sys-files", "sys-settings":
		var d apps.Deployment
		if err = c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: "olares-app-deployment"}, &d); err != nil {
			return b, err
		}
		if d.UID == "" || d.DeletionTimestamp != nil || d.Spec.Template.Annotations["access.olares.io/assertion-proxy"] != "v1" {
			return b, fmt.Errorf("untrusted entry frontend")
		}
		b.AssertionFrontendUID = d.UID
	}
	_, err = b.compile(r)
	return b, err
}
