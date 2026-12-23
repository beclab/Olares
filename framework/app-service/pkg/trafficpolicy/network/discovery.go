package network

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	route "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
)

// Index is rebuilt from complete snapshots. Removing one route never removes
// the other routes to that backend. Rebuild also invalidates the old target.
type Index struct {
	services    map[string]map[string]*core.Service
	entryHosts  []string
	entryErr    error
	identities  map[string][]appIdentity
	callers     map[string][]string
	apps        map[string][]*app.Application
	managers    map[string][]*app.ApplicationManager
	routes      map[string]map[string]string
	proxyRoutes map[string]map[string]string
}

func BuildIndex(apps []app.Application, managers []app.ApplicationManager, routes []route.SharedRouteRegistry, services []core.Service) Index {
	x := Index{
		services: map[string]map[string]*core.Service{}, apps: map[string][]*app.Application{},
		managers: map[string][]*app.ApplicationManager{}, identities: map[string][]appIdentity{},
		routes: map[string]map[string]string{}, proxyRoutes: map[string]map[string]string{},
	}
	for i := range services {
		s := &services[i]
		if x.services[s.Namespace] == nil {
			x.services[s.Namespace] = map[string]*core.Service{}
		}
		x.services[s.Namespace][s.Name] = s
	}
	for i := range apps {
		a := &apps[i]
		if a.UID != "" && a.DeletionTimestamp == nil {
			x.apps[a.Spec.Namespace] = append(x.apps[a.Spec.Namespace], a)
		}
	}
	for i := range managers {
		a := &managers[i]
		if a.UID != "" && a.DeletionTimestamp == nil {
			x.indexManager(a)
			x.managers[a.Spec.AppName] = append(x.managers[a.Spec.AppName], a)
		}
	}
	for i := range routes {
		r := &routes[i]
		ref := r.Spec.Upstream
		ns := ref.ServiceNamespace
		if ns == "" {
			ns = r.Namespace
		}
		svc := x.services[ns][ref.ServiceName]
		if proof, ok := RouteEvidence(r, svc); ok {
			if x.routes[ns] == nil {
				x.routes[ns] = map[string]string{}
			}
			x.routes[ns][string(r.UID)] = proof
			// Only Services targeting pods require ingress from the mesh control plane.
			if len(svc.Spec.Selector) > 0 {
				if x.proxyRoutes[ns] == nil {
					x.proxyRoutes[ns] = map[string]string{}
				}
				x.proxyRoutes[ns][string(r.UID)] = proof
			}
		}
	}
	return x
}

func (x Index) For(ns *core.Namespace) (Inputs, error) {
	in := Inputs{Namespace: ns, Routes: x.routes[ns.Name], ProxyRoutes: x.proxyRoutes[ns.Name], JWKS: 8444}
	l := ns.Labels
	owner := l[security.NamespaceOwnerLabel]
	if owner != "" && !strings.HasPrefix(ns.Name, "user-") && l[constants.AppSharedLabel] != constants.AppSharedTrue {
		for _, a := range x.apps[ns.Name] {
			if a.Spec.Name+"-"+owner != ns.Name || a.Name != ns.Name+"-"+a.Spec.Name {
				continue
			}
			if a.Spec.Owner != owner {
				return Inputs{}, fmt.Errorf("application owner mismatch")
			}
			if raw := a.Spec.Settings["clusterAppRef"]; raw != "" {
				in.References = append(in.References, strings.Split(raw, ",")...)
			}
		}
	} else if owner == "" && l[security.NamespaceSharedLabel] == "true" {
		name := l[constants.ApplicationNameLabel]
		installer := l[constants.ApplicationInstallUserLabel]
		for _, m := range x.managers[name] {
			if installer == "" || m.Spec.AppOwner != installer || m.Spec.AppNamespace != name+"-"+installer {
				continue
			}
			var config struct{ AppScope struct{ AppRef []string } }
			if json.Unmarshal([]byte(m.Spec.Config), &config) != nil {
				return Inputs{}, fmt.Errorf("invalid shared dependencies")
			}
			in.References = append(in.References, name)
			in.References = append(in.References, config.AppScope.AppRef...)
		}
	}
	if slices.ContainsFunc(x.apps[ns.Name], hasDirectPorts) {
		in.direct = x.directTargets(ns)
		if len(in.direct) > 0 {
			in.EntryHosts = x.entryHosts
		}
	}
	return in, nil
}

func routeAnnotations(routes map[string]string) (map[string]string, error) {
	b, err := json.Marshal(routes)
	if err != nil || len(b) > 200*1024 {
		return nil, fmt.Errorf("invalid or oversized route inventory")
	}
	return map[string]string{RouteKey: string(b)}, nil
}
