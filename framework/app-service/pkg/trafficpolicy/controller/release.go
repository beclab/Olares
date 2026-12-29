package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type releaseScope struct {
	namespaces map[string]types.UID
	wizard     struct {
		Namespace string
		network.Bootstrap
	}
}

var platforms = []string{"os-framework", "os-platform", "os-network", "os-gateway", "os-mesh", "os-protected"}

// Helm supplies identities only. A partial release must never become ready
// just because one namespace was reconciled successfully.
func (c *Controller) configureRelease(raw, wizard string) error {
	var scope releaseScope
	if err := json.Unmarshal([]byte(raw), &scope.namespaces); err != nil {
		return errors.New("invalid traffic namespaces")
	}
	ids := scope.namespaces
	for _, ns := range platforms {
		if ids[ns] == "" {
			return fmt.Errorf("missing platform namespace %s", ns)
		}
	}
	if len(ids) <= len(platforms) {
		return errors.New("missing initial tenant")
	}
	for name, uid := range ids {
		user, tenant := strings.CutPrefix(name, "user-space-")
		if uid == "" || !slices.Contains(platforms, name) && (!tenant || user == "" || len(validation.IsDNS1123Label(name)) != 0) {
			return fmt.Errorf("invalid traffic namespace %s", name)
		}
	}
	if wizard != "" {
		w := &scope.wizard
		if json.Unmarshal([]byte(wizard), w) != nil || !strings.HasPrefix(w.Namespace, "user-space-") || ids[w.Namespace] == "" || w.Node == "" || w.Pin == "" {
			return errors.New("invalid Wizard identity")
		}
	}
	ids[Control] = c.Installation
	c.release = scope
	for name := range ids {
		c.status.record(name, false)
	}
	return nil
}

func ownerOf(ns string) string {
	user, ok := strings.CutPrefix(ns, "user-space-")
	if ok {
		return user
	}
	return ""
}

func (c *Controller) baseline(name string) Inventory {
	inv := Inventory{UID: c.release.namespaces[name], Owner: ownerOf(name), State: network.Complete}
	if w := c.release.wizard; w.Namespace == name {
		inv.Wizard = &w.Bootstrap
	}
	if name == Control {
		return inv
	}
	// Tenant ingress has fixed peers and never needs to scan other tenants.
	var sources []string
	if inv.Owner != "" {
		sources = []string{"os-gateway", "os-framework", name}
	} else {
		sources = slices.Sorted(maps.Keys(c.release.namespaces))
	}
	for _, ns := range sources {
		if services := network.BaselineServices(name, ns); len(services) > 0 {
			inv.Dependencies = append(inv.Dependencies, Source{Namespace: ns, UID: c.release.namespaces[ns], Owner: ownerOf(ns), Services: services})
		}
	}
	return inv
}

// GPU can be installed separately. Never adopt a namespace by name alone.
func (c *Controller) gpu(ctx context.Context) (Inventory, error) {
	var ns core.Namespace
	if err := c.Live.Get(ctx, client.ObjectKey{Name: "os-gpu"}, &ns); err != nil {
		return Inventory{}, client.IgnoreNotFound(err)
	}
	if ns.DeletionTimestamp != nil || ns.Annotations[Installation] != string(c.Installation) || ns.Labels["app.kubernetes.io/managed-by"] != "Helm" || ns.Annotations["meta.helm.sh/release-name"] != "hami" || ns.Annotations["meta.helm.sh/release-namespace"] != "kube-system" {
		return Inventory{}, nil
	}
	return Inventory{UID: ns.UID, State: network.Complete}, nil
}
