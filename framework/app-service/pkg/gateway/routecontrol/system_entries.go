package routecontrol

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const entrySeed = "gateway.olares.io/entry-namespace"

func entryOwner(ctx context.Context, c client.Reader, name string) (EntryBinding, error) {
	b, _, err := entryOwnerState(ctx, c, name)
	return b, err
}

func entryOwnerState(ctx context.Context, c client.Reader, name string) (EntryBinding, *iam.User, error) {
	var b EntryBinding
	read := func(name string) (*iam.User, bool, error) {
		var u iam.User
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &u); err != nil {
			return nil, false, err
		}
		if u.UID == "" || u.DeletionTimestamp != nil || len(validation.IsDNS1123Label(u.Name)) != 0 {
			return nil, false, fmt.Errorf("invalid Entry owner")
		}
		var guest bool
		if flag := u.Annotations["bytetrade.io/is-ephemeral"]; flag != "" {
			var err error
			guest, err = strconv.ParseBool(flag)
			if err != nil {
				return nil, false, fmt.Errorf("invalid guest state")
			}
		}
		return &u, guest, nil
	}
	u, guest, err := read(name)
	owner := u
	if err != nil {
		return b, nil, err
	}
	b.Owner, b.OwnerUID = u.Name, u.UID
	if guest {
		u, guest, err = read(u.Annotations["bytetrade.io/creator"])
		if err != nil || guest || u.UID == b.OwnerUID {
			return b, nil, fmt.Errorf("invalid guest creator")
		}
		b.CreatorUID = u.UID
	}
	b.Zone = u.Annotations["bytetrade.io/zone"]
	if b.Zone != "" && len(validation.IsDNS1123Subdomain(b.Zone)) != 0 {
		return b, nil, fmt.Errorf("invalid owner zone")
	}
	return b, owner, nil
}

// Create intent only. Service and registry UIDs must be approved independently
// before publication. Never adopt a preexisting object or change its receiver.
func seedSystemEntries(ctx context.Context, c client.Client, req reconcile.Request) (reconcile.Result, error) {
	retry := reconcile.Result{RequeueAfter: time.Minute}
	b, owner, err := entryOwnerState(ctx, c, req.Name)
	if err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	if b.Zone == "" {
		return retry, nil
	}
	var ns core.Namespace
	if err = c.Get(ctx, client.ObjectKey{Name: "user-space-" + b.Owner}, &ns); err != nil {
		return retry, client.IgnoreNotFound(err)
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels[entryNamespaceLabel] != "true" {
		return retry, nil
	}
	completed := b.CreatorUID == "" && owner.Annotations["bytetrade.io/wizard-status"] == "completed"
	for _, name := range slices.Sorted(maps.Keys(systems)) {
		entry := systems[name]
		if b.CreatorUID != "" {
			if name != wizardEntry {
				continue
			}
			entry.host = "wizard-" + b.Owner + "."
		}
		key := client.ObjectKey{Namespace: ns.Name, Name: name}
		var existing srr.SharedRouteRegistry
		err = c.Get(ctx, key, &existing)
		if name == wizardEntry && completed {
			if err == nil {
				err = retireWizard(ctx, c, &ns, b, owner.Annotations["bytetrade.io/creator"], &existing)
			}
			if client.IgnoreNotFound(err) != nil {
				return retry, err
			}
			continue
		}
		if err == nil {
			continue
		}
		if !apierrors.IsNotFound(err) {
			return retry, err
		}
		local, _, _ := strings.Cut(b.Zone, ".")
		hosts := slices.Compact([]string{entry.host + b.Zone, entry.host + local + ".olares.local"})
		r := &srr.SharedRouteRegistry{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns.Name,
			Labels:      map[string]string{ManagedByLabel: ManagedByValue, "gateway.olares.io/system-plane": "true"},
			Annotations: map[string]string{"gateway.olares.io/extauth-user": b.Owner, entrySeed: string(ns.UID)}},
			Spec: srr.SharedRouteRegistrySpec{EntranceClass: srr.EntranceClassApplication, RouteMode: srr.RouteModeGateway, HostPatterns: hosts,
				Upstream: srr.UpstreamRef{ServiceName: entry.service, Port: entry.port}}}
		if err = c.Create(ctx, r, client.FieldValidation(metav1.FieldValidationStrict)); err != nil {
			return retry, err
		}
	}
	return retry, nil
}

func setupSystemEntries(mgr ctrl.Manager, c client.Client) error {
	return ctrl.NewControllerManagedBy(mgr).Named("system-entries").For(&iam.User{}).
		Watches(&core.Namespace{}, handler.EnqueueRequestsFromMapFunc(entryNamespaceRequests)).
		Complete(reconcile.Func(func(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
			return seedSystemEntries(ctx, c, req)
		}))
}
