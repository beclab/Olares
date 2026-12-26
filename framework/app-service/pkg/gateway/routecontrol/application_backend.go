package routecontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/access/projection"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Receiver identity is local to one route. It never authorizes an API caller.
type backendIdentity struct {
	Manager, Application, Primary, Namespace, Controller, Account types.UID
	Listener                                                      network.Entrance
}

type installation struct {
	app     app.Application
	manager app.ApplicationManager
}

func installedApp(ctx context.Context, c client.Reader, ns *core.Namespace) (*installation, error) {
	name, owner := ns.Labels[constants.ApplicationNameLabel], ns.Labels[security.NamespaceOwnerLabel]
	if name == "" || owner == "" || ns.Labels[constants.ApplicationInstallUserLabel] != owner || ns.Labels[security.NamespaceTypeLabel] != "" ||
		strings.HasPrefix(ns.Name, "os-") || strings.HasPrefix(ns.Name, "user-") || security.IsPublicNamespace(ns.Name) ||
		ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
		return nil, fmt.Errorf("invalid application space")
	}
	key := client.ObjectKey{Name: app.AppResourceName(name, ns.Name)}
	var i installation
	if err := c.Get(ctx, key, &i.manager); err != nil {
		return nil, err
	}
	m := &i.manager
	if m.UID == "" || m.DeletionTimestamp != nil || m.Spec.Type != app.App || m.Spec.AppName != name || m.Spec.AppOwner != owner || m.Spec.AppNamespace != ns.Name {
		return nil, fmt.Errorf("unregistered installation")
	}
	if err := c.Get(ctx, key, &i.app); err != nil {
		return nil, err
	}
	a := &i.app
	if a.UID == "" || a.DeletionTimestamp != nil || a.Spec.IsSysApp || a.Spec.Namespace != ns.Name || a.Spec.Name != name || a.Spec.Owner != owner || a.Spec.DeploymentName == "" || a.Annotations[access.WorkloadKey] == "" {
		return nil, fmt.Errorf("unregistered application")
	}
	return &i, nil
}

func releaseObject(o meta.Object, release string) bool {
	return o.GetUID() != "" && o.GetDeletionTimestamp() == nil && o.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
		o.GetAnnotations()["meta.helm.sh/release-name"] == release && o.GetAnnotations()["meta.helm.sh/release-namespace"] == o.GetNamespace()
}

// A v2 shared subchart is a separate Helm release. A same-name Service
// found by scanning unrelated shared namespaces is not proof of ownership.
func (i *installation) release(ns *core.Namespace) string {
	if ns.Name == i.app.Spec.Namespace {
		return i.app.Spec.Name
	}
	var cfg struct{ SubCharts []appcfg.Chart }
	if !isSharedWorkloadNamespace(ns) || ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue ||
		ns.Labels[constants.ApplicationNameLabel] != i.app.Spec.Name || ns.Labels[constants.ApplicationInstallUserLabel] == "" ||
		ns.Status.Phase != core.NamespaceActive || json.Unmarshal([]byte(i.manager.Spec.Config), &cfg) != nil {
		return ""
	}
	for _, chart := range cfg.SubCharts {
		if chart.Shared && appcfg.ChartNamespace(&chart, i.app.Spec.Owner) == ns.Name {
			return chart.Name
		}
	}
	return ""
}

func checkedTransport(ctx context.Context, c client.Reader, ns *core.Namespace, pin types.UID) error {
	var policies net.NetworkPolicyList
	if err := c.List(ctx, &policies, client.InNamespace(ns.Name)); err != nil {
		return err
	}
	return projection.ValidateTransport(&policies, ns.Name, ns.UID, pin)
}

// Validate the primary even when a Service selects an auxiliary release
// workload. Never silently fall back to default after losing an account pin.
func (i *installation) primary(ctx context.Context, c client.Reader) error {
	a := &i.app
	key := client.ObjectKey{Namespace: a.Spec.Namespace, Name: a.Spec.DeploymentName}
	var d apps.Deployment
	var s apps.StatefulSet
	if err := client.IgnoreNotFound(c.Get(ctx, key, &d)); err != nil {
		return err
	}
	if err := client.IgnoreNotFound(c.Get(ctx, key, &s)); err != nil {
		return err
	}
	var work meta.Object = &d
	account := d.Spec.Template.Spec.ServiceAccountName
	if s.UID != "" {
		if d.UID != "" {
			return fmt.Errorf("ambiguous primary workload")
		}
		work, account = &s, s.Spec.Template.Spec.ServiceAccountName
	}
	if !releaseObject(work, a.Spec.Name) || string(work.GetUID()) != a.Annotations[access.WorkloadKey] {
		return fmt.Errorf("unbound primary workload")
	}
	name, uid := a.Annotations[access.AccountNameKey], a.Annotations[access.AccountKey]
	if (account == "" || account == "default") && name == "" && uid == "" {
		return nil
	}
	if name == "" || name == "default" || name != account || uid == "" {
		return fmt.Errorf("invalid application account")
	}
	var sa core.ServiceAccount
	if err := c.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: name}, &sa); err != nil {
		return err
	}
	if sa.DeletionTimestamp != nil || string(sa.UID) != uid {
		return fmt.Errorf("application account changed")
	}
	return nil
}

func receiverTemplate(t *core.PodTemplateSpec, selector *meta.LabelSelector, p *core.Pod, ns *core.Namespace) bool {
	account := t.Spec.ServiceAccountName
	if account == "" {
		account = "default"
	}
	inject := t.Annotations["linkerd.io/inject"]
	if inject == "" {
		inject = ns.Annotations["linkerd.io/inject"]
	}
	sel, err := meta.LabelSelectorAsSelector(selector)
	return !t.Spec.HostNetwork && inject == "enabled" && account == p.Spec.ServiceAccountName && err == nil && selector != nil && !sel.Empty() && sel.Matches(labels.Set(t.Labels)) && sel.Matches(labels.Set(p.Labels))
}

// Resolve each selected Pod through its controller chain, not a Pod label
// or the assumption that every entrance targets the primary Deployment.
func backendController(ctx context.Context, c client.Reader, p *core.Pod, space *core.Namespace, release string, selector *map[string]string) (types.UID, error) {
	ref := meta.GetControllerOf(p)
	if ref == nil || ref.APIVersion != "apps/v1" || ref.UID == "" {
		return "", fmt.Errorf("unowned backend Pod")
	}
	key := client.ObjectKey{Namespace: p.Namespace, Name: ref.Name}
	if ref.Kind == "ReplicaSet" {
		var rs apps.ReplicaSet
		if err := c.Get(ctx, key, &rs); err != nil {
			return "", err
		}
		ref = meta.GetControllerOf(&rs)
		if rs.DeletionTimestamp != nil || !meta.IsControlledBy(p, &rs) || ref == nil || ref.APIVersion != "apps/v1" || ref.Kind != "Deployment" || ref.UID == "" {
			return "", fmt.Errorf("unbound backend ReplicaSet")
		}
		key.Name = ref.Name
		var d apps.Deployment
		if err := c.Get(ctx, key, &d); err != nil {
			return "", err
		}
		if releaseObject(&d, release) && ref.UID == d.UID && receiverTemplate(&d.Spec.Template, d.Spec.Selector, p, space) {
			if len(d.Spec.Selector.MatchLabels) != 0 && len(d.Spec.Selector.MatchExpressions) == 0 {
				*selector = maps.Clone(d.Spec.Selector.MatchLabels)
			}
			return d.UID, nil
		}
	} else if ref.Kind == "StatefulSet" {
		var s apps.StatefulSet
		if err := c.Get(ctx, key, &s); err != nil {
			return "", err
		}
		if releaseObject(&s, release) && ref.UID == s.UID && receiverTemplate(&s.Spec.Template, s.Spec.Selector, p, space) {
			if len(s.Spec.Selector.MatchLabels) != 0 && len(s.Spec.Selector.MatchExpressions) == 0 {
				*selector = maps.Clone(s.Spec.Selector.MatchLabels)
			}
			return s.UID, nil
		}
	}
	return "", fmt.Errorf("foreign backend controller")
}

func (i *installation) backend(ctx context.Context, c client.Reader, space *core.Namespace, svc *core.Service, r *srr.SharedRouteRegistry) (backendIdentity, error) {
	id := backendIdentity{Manager: i.manager.UID, Application: i.app.UID, Primary: types.UID(i.app.Annotations[access.WorkloadKey]), Namespace: space.UID}
	release := i.release(space)
	if release == "" || !releaseObject(svc, release) || svc.Namespace != space.Name || space.UID == "" || space.DeletionTimestamp != nil || space.Status.Phase != core.NamespaceActive ||
		svc.Spec.Type != core.ServiceTypeClusterIP || svc.Spec.PublishNotReadyAddresses || len(svc.Spec.Selector) == 0 {
		return id, fmt.Errorf("unbound application service")
	}
	listener := network.Entrance{Namespace: space.Name, NamespaceUID: space.UID, Selector: maps.Clone(svc.Spec.Selector)}
	var shared []podPort
	if appcfg.IsShared(&i.app) && space.Name == i.app.Spec.Namespace && r.Spec.EntranceClass == srr.EntranceClassApplication {
		if i.app.Spec.Owner == "" {
			return id, fmt.Errorf("missing private entrance owner")
		}
		var err error
		if shared, err = i.sharedPorts(ctx, c); err != nil {
			return id, err
		}
		// Shared user pages are opened by every local viewer. Keep the
		// backend limited to the gateway identity; authLevel is enforced
		// on L4 and AGW, including anonymous public/internal access.
		listener.Owner = ""
	}
	var account string
	controllers := map[types.UID]meta.OwnerReference{}
	ready, err := meshedEndpoints(ctx, c, svc, r.Spec.Upstream, func(p *core.Pod) error {
		ref := meta.GetControllerOf(p)
		if ref == nil || ref.UID == "" || p.Spec.ServiceAccountName == "" || !labels.SelectorFromSet(svc.Spec.Selector).Matches(labels.Set(p.Labels)) {
			return fmt.Errorf("unbound receiver Pod")
		}
		if prior, ok := controllers[ref.UID]; ok {
			if prior.APIVersion != ref.APIVersion || prior.Kind != ref.Kind || prior.Name != ref.Name {
				return fmt.Errorf("inconsistent backend controller")
			}
		} else {
			uid, err := backendController(ctx, c, p, space, release, &listener.Selector)
			if err != nil {
				return err
			}
			if id.Controller != "" && id.Controller != uid {
				return fmt.Errorf("ambiguous application receiver")
			}
			id.Controller = uid
			controllers[ref.UID] = *ref
		}
		if account != "" && account != p.Spec.ServiceAccountName {
			return fmt.Errorf("ambiguous receiver account")
		}
		account = p.Spec.ServiceAccountName
		return nil
	}, func(p *core.Pod, port int32) error {
		if listener.Port != 0 && listener.Port != port {
			return fmt.Errorf("inconsistent entrance port")
		}
		// Linkerd allows one Server per port, and a shared API has callers other
		// than the owner. The gateway still authenticates each route separately.
		if slices.ContainsFunc(shared, func(t podPort) bool { return t.matches(p, port) }) {
			listener.Owner = ""
		}
		listener.Port = port
		for _, ctr := range p.Spec.Containers {
			for _, probe := range []*core.Probe{ctr.StartupProbe, ctr.LivenessProbe, ctr.ReadinessProbe} {
				if probe == nil || probe.HTTPGet == nil {
					continue
				}
				get := probe.HTTPGet
				target := get.Port.IntVal
				if get.Port.Type == intstr.String {
					target, _ = access.ContainerPort([]core.Container{ctr}, get.Port)
				}
				if target != port {
					continue
				}
				path, _, _ := strings.Cut(get.Path, "?")
				if path == "" {
					path = "/"
				}
				if !strings.HasPrefix(path, "/") || len(path) > 1024 || get.Scheme == core.URISchemeHTTPS {
					return fmt.Errorf("unsupported entrance probe")
				}
				listener.Probes = append(listener.Probes, path)
			}
		}
		return nil
	})
	if err != nil {
		return id, err
	}
	if !ready || listener.Port <= 0 || listener.Port > 65535 {
		return id, fmt.Errorf("waiting for ready meshed endpoints")
	}
	var sa core.ServiceAccount
	if err = c.Get(ctx, client.ObjectKey{Namespace: space.Name, Name: account}, &sa); err != nil {
		return id, err
	}
	if sa.UID == "" || sa.DeletionTimestamp != nil {
		return id, fmt.Errorf("unavailable receiver identity")
	}
	id.Account = sa.UID
	slices.Sort(listener.Probes)
	listener.Probes = slices.Compact(listener.Probes)
	listener.Workload = id.Controller
	listener.Proof, _ = network.RouteEvidence(r, svc)
	id.Listener = listener
	return id, nil
}

// podPort is the listener behind a Service port, possibly by container port name.
type podPort struct {
	selector labels.Selector
	target   intstr.IntOrString
}

func (t podPort) matches(p *core.Pod, port int32) bool {
	if !t.selector.Matches(labels.Set(p.Labels)) {
		return false
	}
	target := t.target.IntVal
	if t.target.Type == intstr.String {
		target, _ = access.ContainerPort(p.Spec.Containers, t.target)
	}
	return target == port
}

// Resolve the application's shared APIs with the port its routes publish. An
// absent or unresolvable Service cannot be enrolled, so it shares no listener.
func (i *installation) sharedPorts(ctx context.Context, c client.Reader) ([]podPort, error) {
	var out []podPort
	for _, e := range i.app.Spec.SharedEntrances {
		if e.Host == "" {
			continue
		}
		var svc core.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: i.app.Spec.Namespace, Name: e.Host}, &svc); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		port := gateway.HTTPPort(&svc, e.Port)
		for _, sp := range svc.Spec.Ports {
			if sp.Port != port || sp.Protocol != core.ProtocolTCP || len(svc.Spec.Selector) == 0 {
				continue
			}
			target := sp.TargetPort
			if target == (intstr.IntOrString{}) {
				target = intstr.FromInt32(sp.Port)
			}
			out = append(out, podPort{labels.SelectorFromSet(svc.Spec.Selector), target})
		}
	}
	return out, nil
}
