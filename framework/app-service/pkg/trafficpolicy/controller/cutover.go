package controller

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// A network baseline can be ready before any user apps exist. Check access
// only on demand, after the installer has rolled out this tenant's apps.
type accessCheck struct {
	required   map[string]string
	projection string
}

func newAccessCheck(raw, projection string, namespaces map[string]types.UID) (*accessCheck, error) {
	a := &accessCheck{projection: projection}
	if len(projection) != 64 || json.Unmarshal([]byte(raw), &a.required) != nil || len(a.required) == 0 {
		return nil, errors.New("invalid traffic cutover requirements")
	}
	for name, scope := range a.required {
		if name == "" || (scope != "tenant" && scope != "wizard" && (namespaces[scope] == "" || !strings.HasPrefix(scope, "os-"))) {
			return nil, errors.New("invalid traffic cutover scope")
		}
	}
	return a, nil
}

// Use the existing tenant receipt and its resourceVersion. A concurrent
// enrollment, route update or new request invalidates the write.
func (c *Controller) checkAccess(ctx context.Context, key client.ObjectKey) (reconcile.Result, error) {
	var done reconcile.Result
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var receipt core.ConfigMap
	if err := c.Live.Get(ctx, key, &receipt); err != nil {
		return done, client.IgnoreNotFound(err)
	}
	check := receipt.Data["access-check"]
	if check == "" || check == receipt.Data["access-ready"] || receipt.DeletionTimestamp != nil {
		return done, nil
	}
	// Stop polling abandoned checks. Each retry carries a fresh nonce.
	ownerUID := receipt.Annotations[TenantUID]
	spaceUID := receipt.Annotations["access.olares.io/namespace-uid"]
	prefix := strings.Join([]string{c.cutover.projection, string(receipt.UID), ownerUID, spaceUID, ""}, "/")
	request, matches := strings.CutPrefix(check, prefix)
	deadline, nonce, ok := strings.Cut(request, "/")
	if !matches || !ok || nonce == "" {
		return done, nil
	}
	until, err := time.Parse(time.RFC3339, deadline)
	if remaining := time.Until(until); err != nil || remaining <= 0 || remaining > 6*time.Minute {
		return done, nil
	}
	if err := c.identity(ctx); err != nil {
		return done, err
	}
	space := strings.TrimPrefix(key.Name, "entry-")
	owner := ownerOf(space)
	if owner == "" || receipt.UID == "" || ownerUID == "" || spaceUID == "" || receipt.Annotations[Installation] != string(c.Installation) {
		return done, errors.New("invalid cutover receipt")
	}
	t, err := c.bind(ctx, space, types.UID(spaceUID), owner)
	if err != nil {
		return done, err
	}
	ns := t.Namespace
	if ns.Labels[entryEnabled] != "true" || ns.Labels["bytetrade.io/ns-owner"] != owner || ns.Labels["bytetrade.io/ns-type"] != "user-space" || ns.Status.Phase != core.NamespaceActive {
		return done, errors.New("inactive tenant entry")
	}
	if ns.Annotations[RuntimeTenant] != "" {
		if ns.Annotations[RuntimeTenant] != string(c.Installation) || ns.Annotations[TenantUID] != ownerUID || c.release.namespaces[space] != "" {
			return done, errors.New("runtime tenant changed")
		}
	} else if c.release.namespaces[space] != ns.UID {
		return done, errors.New("release tenant changed")
	}
	var user iam.User
	if err := c.reader.Get(ctx, client.ObjectKey{Name: owner}, &user); err != nil {
		return done, err
	}
	if user.DeletionTimestamp != nil || string(user.UID) != ownerUID {
		return done, errors.New("tenant account changed")
	}
	ready, err := c.cutover.ready(ctx, c.Live, c.Installation, space, user.Annotations["bytetrade.io/wizard-status"] == "completed")
	if err != nil {
		return done, err
	}
	if !ready {
		return reconcile.Result{RequeueAfter: 2 * time.Second}, nil
	}
	receipt.Data["access-ready"] = check
	return done, c.Update(ctx, &receipt)
}

func (a *accessCheck) ready(ctx context.Context, live client.Reader, installation types.UID, space string, activated bool) (bool, error) {
	objects := map[string]*unstructured.Unstructured{}
	for _, kind := range []string{"AppCapabilitySet", "AppAccessPolicy"} {
		list := new(unstructured.UnstructuredList)
		list.SetAPIVersion(access.Group + "/" + access.Version)
		list.SetKind(kind + "List")
		if err := live.List(ctx, list, client.InNamespace(Control), client.MatchingLabels{network.ManagedBy: "Helm"}); err != nil {
			return false, err
		}
		if list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
			return false, errors.New("partial access release")
		}
		for i := range list.Items {
			o := &list.Items[i]
			if projection.OwnedDeclaration(o, kind, installation) {
				objects[kind+"/"+o.GetName()] = o
			}
		}
	}
	for name, scope := range a.required {
		if scope == "wizard" && activated {
			continue
		}
		if scope == "tenant" || scope == "wizard" {
			scope = space
		}
		p := objects["AppAccessPolicy/"+name]
		if p == nil {
			return false, nil
		}
		target, _, _ := unstructured.NestedString(p.Object, "spec", "system", "targetRef")
		revision, _, _ := unstructured.NestedString(p.Object, "status", "observedProjection")
		release := access.SystemRelease{Policy: p, Set: objects["AppCapabilitySet/"+target]}
		bindings, ok := release.ObservedBindings()
		if !ok || revision != a.projection || bindings[scope] == "" {
			return false, nil
		}
	}
	return true, nil
}
