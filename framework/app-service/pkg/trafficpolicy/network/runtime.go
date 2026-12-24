package network

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	route "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/telemetry"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	admission "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const Receipt = "traffic-policy-status"
const Guard = "olares-network-writer"

type Identity struct {
	WizardNamespace       string
	Installation, Account types.UID
	Revision              string
	HelmInstaller         string
	JWKS                  int32
}
type executor struct {
	Identity
	mesh    dynamic.Interface
	catalog *Catalog
	kube    kubernetes.Interface
	reader  client.Reader
	state   networkState
}

// The admission plugin observes the Helm objects asynchronously. A successful
// dry run is not proof of enforcement, nor is a denial from another policy.
func waitForWriter(ctx context.Context, k kubernetes.Interface, interval, timeout time.Duration) error {
	probe := &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "olares-guard-probe", Namespace: ControlNamespace}}
	api := k.NetworkingV1().NetworkPolicies(probe.Namespace)
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		result, err := api.Create(ctx, probe, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
		switch {
		case apierrors.IsForbidden(err):
			if strings.Contains(err.Error(), "ValidatingAdmissionPolicy '"+Guard+"' with binding '"+Guard+"' denied request:") {
				return true, nil
			}
		case err == nil:
			if result == nil || result.Name != probe.Name || result.Namespace != probe.Namespace {
				return false, errors.New("write guard accepted an invalid policy with an unexpected dry-run response")
			}
			return false, nil
		case apierrors.IsTooManyRequests(err), apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), apierrors.IsServiceUnavailable(err):
			return false, nil
		}
		return false, err
	})
	if err != nil {
		return fmt.Errorf("write guard not active: %w", err)
	}
	return nil
}

func Run(ctx context.Context, cfg *rest.Config, id Identity, probeAddress string) error {
	return RunWithProjection(ctx, cfg, id, probeAddress, nil)
}

// RunWithProjection starts both writers only after the admission guard is active.
func RunWithProjection(ctx context.Context, cfg *rest.Config, id Identity, probeAddress string, project func(context.Context)) error {
	if id.Installation == "" || id.Account == "" || id.Revision == "" || id.HelmInstaller == "" || id.JWKS <= 0 || id.JWKS > 65535 {
		return fmt.Errorf("invalid executor configuration")
	}
	c, err := Load()
	if err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{app.AddToScheme, route.AddToScheme, core.AddToScheme, apps.AddToScheme} {
		if err := register(scheme); err != nil {
			return err
		}
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	r, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	m, err := metadata.NewForConfig(cfg)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	e := executor{Identity: id, mesh: dc, catalog: c, kube: k, reader: r}
	if err := waitForWriter(ctx, k, time.Second, 45*time.Second); err != nil {
		return err
	}
	ready := &readiness{}
	mux := http.NewServeMux()
	mux.Handle("/readyz", ready)
	mux.Handle("GET /metrics", telemetry.Handler())
	server := &http.Server{Addr: probeAddress, Handler: mux, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second}
	defer server.Close()
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.ListenAndServe() }()

	events := &namespaceQueue{wizardNamespace: id.WizardNamespace}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	if project != nil {
		go project(run)
	}
	for _, resource := range []schema.GroupVersionResource{
		core.SchemeGroupVersion.WithResource("namespaces"), core.SchemeGroupVersion.WithResource("nodes"),
		core.SchemeGroupVersion.WithResource("services"), net.SchemeGroupVersion.WithResource("networkpolicies"),
		app.GroupVersion.WithResource("applications"), app.GroupVersion.WithResource("applicationmanagers"),
		route.GroupVersion.WithResource("sharedrouteregistries"), gatewayAPI,
	} {
		go observe(run, m.Resource(resource), resource, events)
	}
	go observe(run, m.Resource(endpointSlices).Namespace("os-framework"), endpointSlices, events)
	if id.WizardNamespace != "" {
		go observe(run, m.Resource(endpointSlices).Namespace(id.WizardNamespace), endpointSlices, events)
		go observe(run, m.Resource(access.WizardUsers), access.WizardUsers, events)
	}
	return e.process(run, events, ready, serverErr)
}

var gatewayAPI = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}

// The initial watch and reconnects close the gap between snapshots.
func observe(ctx context.Context, r metadata.ResourceInterface, resource schema.GroupVersionResource, events *namespaceQueue) {
	opts := meta.ListOptions{TimeoutSeconds: ptr.To(int64(300))}
	if resource == access.WizardUsers {
		opts.FieldSelector = "metadata.name=" + strings.TrimPrefix(events.wizardNamespace, "user-space-")
	}
	for ctx.Err() == nil {
		w, err := r.Watch(ctx, opts)
		if err == nil {
			events.invalidate()
			for event := range w.ResultChan() {
				if event.Type == watch.Error {
					break
				}
				if event.Type == watch.Bookmark {
					continue
				}
				obj, ok := event.Object.(*meta.PartialObjectMetadata)
				if !ok {
					events.invalidate()
					continue
				}
				if event.Type == watch.Deleted && resource.Resource == "namespaces" && obj.Name == ControlNamespace {
					events.invalidate()
					continue
				}
				events.add(resource.Resource, obj)
			}
			w.Stop()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (e *executor) verify(ctx context.Context) error {
	who, err := e.kube.AuthenticationV1().SelfSubjectReviews().Create(ctx, &auth.SelfSubjectReview{}, meta.CreateOptions{})
	if err != nil {
		return err
	}
	user := who.Status.UserInfo
	if user.Username != "system:serviceaccount:"+ControlNamespace+":"+Executor || types.UID(user.UID) != e.Account {
		return fmt.Errorf("unexpected executor identity")
	}
	ns, err := e.kube.CoreV1().Namespaces().Get(ctx, ControlNamespace, meta.GetOptions{})
	if err != nil {
		return err
	}
	if ns.UID != e.Installation || ns.DeletionTimestamp != nil {
		return fmt.Errorf("installation replaced")
	}
	api := e.kube.AdmissionregistrationV1()
	for _, name := range []string{Guard, meshGuard} {
		p, err := api.ValidatingAdmissionPolicies().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		b, err := api.ValidatingAdmissionPolicyBindings().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if !validGuard(p, string(e.Account), e.HelmInstaller) || p.DeletionTimestamp != nil || b.DeletionTimestamp != nil || p.Spec.FailurePolicy == nil || *p.Spec.FailurePolicy != admission.Fail ||
			p.Annotations[InstallationKey] != string(ns.UID) || b.Spec.PolicyName != name || len(b.Spec.ValidationActions) != 1 || b.Spec.ValidationActions[0] != admission.Deny || b.Spec.MatchResources != nil || b.Spec.ParamRef != nil {
			return fmt.Errorf("invalid admission guard %s", name)
		}
	}
	return nil
}

func isInfrastructure(ns string) bool {
	return security.IsUnderLayerNamespace(ns) || slices.Contains(platformNamespaces, ns)
}

// Keep admission predicates pinned to the release even if their annotations
// survive a partial update. The contract test decodes the actual chart.
func writerPolicyDigest(p *admission.ValidatingAdmissionPolicy, sa, installer string) string {
	var values []string
	for _, v := range p.Spec.Variables {
		values = append(values, v.Name, v.Expression)
	}
	for _, v := range p.Spec.Validations {
		expr := strings.ReplaceAll(v.Expression, "'"+sa+"'", "'<account>'")
		if uid := p.Annotations[InstallationKey]; uid != "" {
			expr = strings.ReplaceAll(expr, "'"+uid+"'", "'<installation>'")
		}
		if installer != "" {
			expr = strings.ReplaceAll(expr, "'"+installer+"'", "'<installer>'")
		}
		values = append(values, expr)
	}
	return digest(values)
}

const meshGuard = "olares-mesh-transport"

func validGuard(p *admission.ValidatingAdmissionPolicy, sa, installer string) bool {
	m := p.Spec.MatchConstraints
	if p.Spec.ParamKind != nil || m == nil || len(m.ResourceRules) != 1 || len(m.ExcludeResourceRules)+len(p.Spec.MatchConditions) > 0 || !emptySelector(m.NamespaceSelector) || !emptySelector(m.ObjectSelector) {
		return false
	}
	r := m.ResourceRules[0]
	if r.Scope != nil && *r.Scope != admission.AllScopes && *r.Scope != admission.NamespacedScope {
		return false
	}
	if p.Name == meshGuard {
		return len(p.Spec.Validations) == 5 && len(r.ResourceNames) == 0 && slices.Equal(r.APIGroups, []string{""}) &&
			slices.Equal(r.APIVersions, []string{"v1"}) && slices.Equal(r.Resources, []string{"pods", "pods/ephemeralcontainers"}) &&
			slices.Equal(r.Operations, []admission.OperationType{admission.Create, admission.Update}) &&
			writerPolicyDigest(p, sa, installer) == "32617e181267a94df0de7fe750c7c8458ac5ef01fedcd5a3013fc4a02928fbb4"
	}
	return p.Name == Guard && len(p.Spec.Validations) == 1 && len(r.ResourceNames) == 0 && slices.Equal(r.APIGroups, []string{"networking.k8s.io"}) && slices.Equal(r.APIVersions, []string{"v1"}) && slices.Equal(r.Resources, []string{"networkpolicies"}) && slices.Equal(r.Operations, []admission.OperationType{admission.Create, admission.Update, admission.Delete}) && writerPolicyDigest(p, sa, installer) == "5a05ab9d083465ee1cdfc1b68be5fcf040cdb392945fbb573b86512e740ddd89"
}
func emptySelector(s *meta.LabelSelector) bool {
	return s == nil || len(s.MatchLabels)+len(s.MatchExpressions) == 0
}

func (e *executor) inputs(ctx context.Context, batch changeSet, spaces []core.Namespace) (Index, error) {
	var apps app.ApplicationList
	var mgrs app.ApplicationManagerList
	var routes route.SharedRouteRegistryList
	// Platform and internal tenant baselines do not consume application
	// records. Gateway peer selection and cluster-scoped changes do.
	lists := []client.ObjectList{&routes}
	wide := batch.all || batch.dependencies || batch.includes("os-gateway")
	if wide || slices.ContainsFunc(spaces, func(ns core.Namespace) bool {
		user, _ := security.IsUserInternalNamespaces(ns.Name)
		return !user && !isInfrastructure(ns.Name)
	}) {
		lists = append(lists, &apps, &mgrs)
	}
	for _, l := range lists {
		err := e.reader.List(ctx, l)
		if apiMeta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			return Index{}, fmt.Errorf("application inventory unavailable: %w", err)
		}
		if err != nil {
			return Index{}, err
		}
		if l.GetContinue() != "" || l.GetResourceVersion() == "" {
			return Index{}, fmt.Errorf("partial dependency list")
		}
	}
	if !wide {
		// The upstream may be in another namespace than the route itself.
		// Limit Service inventory to the affected namespaces.
		var services []core.Service
		seen := map[types.NamespacedName]bool{}
		// Check every HTTP alias and L4 Service in each affected app namespace.
		listed := map[string]bool{}
		for i := range apps.Items {
			a := &apps.Items[i]
			ns := a.Spec.Namespace
			if !batch.includes(ns) || listed[ns] || !hasDirectPorts(a) {
				continue
			}
			list, err := e.kube.CoreV1().Services(ns).List(ctx, meta.ListOptions{})
			if err != nil {
				return Index{}, err
			}
			if list.Continue != "" || list.ResourceVersion == "" {
				return Index{}, fmt.Errorf("partial application services")
			}
			services = append(services, list.Items...)
			listed[ns] = true
		}
		for i := range routes.Items {
			r := &routes.Items[i]
			key := types.NamespacedName{Namespace: r.Spec.Upstream.ServiceNamespace, Name: r.Spec.Upstream.ServiceName}
			if key.Namespace == "" {
				key.Namespace = r.Namespace
			}
			if !batch.includes(key.Namespace) || listed[key.Namespace] || seen[key] || key.Name == "" {
				continue
			}
			seen[key] = true
			svc, err := e.kube.CoreV1().Services(key.Namespace).Get(ctx, key.Name, meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return Index{}, err
			}
			services = append(services, *svc)
		}
		return BuildIndex(apps.Items, mgrs.Items, routes.Items, services), nil
	}
	services, err := e.kube.CoreV1().Services("").List(ctx, meta.ListOptions{})
	if err != nil {
		return Index{}, err
	}
	if services.Continue != "" || services.ResourceVersion == "" {
		return Index{}, fmt.Errorf("partial service list")
	}
	return BuildIndex(apps.Items, mgrs.Items, routes.Items, services.Items), nil
}

// Cached values are invalidation hints only. Never authorize from a prior
// application, route or node snapshot.
type networkState struct {
	initialized, completed bool
	dependencies           map[string]dependency
	tunnels, addresses     string
	system                 []core.Namespace
}

// Application and manager resources are cluster-scoped. A route can also
// move across namespaces. Compare both sides, including removals and
// shared chart dependencies, rather than trusting the event namespace.
type dependency struct {
	identities          []appIdentity
	pendingEntrance     bool
	references          []string
	routes, proxyRoutes map[string]string
	direct              []directTarget
	entryHosts          []string
	invalid             bool
}

func (x Index) dependencyFor(ns *core.Namespace) dependency {
	in, err := x.For(ns)
	slices.Sort(in.References)
	return dependency{
		pendingEntrance: x.pendingEntrance(ns), identities: x.identities[ns.Name], references: in.References, routes: in.Routes,
		proxyRoutes: in.ProxyRoutes, direct: in.direct, entryHosts: in.EntryHosts, invalid: err != nil,
	}
}

func (s *networkState) changed(batch *changeSet, x Index, spaces []core.Namespace) {
	next := make(map[string]dependency, len(spaces))
	for i := range spaces {
		ns := &spaces[i]
		value := x.dependencyFor(ns)
		next[ns.Name] = value
		old, ok := s.dependencies[ns.Name]
		if !ok || !reflect.DeepEqual(old, value) {
			batch.enqueue(ns.Name)
		}
		if !slices.Equal(old.identities, value.identities) {
			batch.enqueue("os-gateway")
		}
	}
	for ns := range s.dependencies {
		if _, ok := next[ns]; !ok {
			batch.enqueue(ns)
			batch.enqueue("os-gateway")
		}
	}
	s.dependencies = next
	s.initialized = true
}

func (state *networkState) invalidateNodes(batch *changeSet, nodes *core.NodeList, tunnels []string) []string {
	var addresses []string
	for _, node := range nodes.Items {
		if node.UID == "" || node.DeletionTimestamp != nil {
			continue
		}
		for _, addr := range node.Status.Addresses {
			if addr.Type == core.NodeInternalIP {
				if ip, err := netip.ParseAddr(addr.Address); err == nil && ip.IsGlobalUnicast() {
					addresses = append(addresses, netip.PrefixFrom(ip, ip.BitLen()).String())
				}
			}
		}
	}
	slices.Sort(addresses)
	if hash := digest(tunnels); hash != state.tunnels {
		batch.all = true
		state.tunnels = hash
	}
	if hash := digest(addresses); hash != state.addresses {
		for name, dep := range state.dependencies {
			if len(dep.routes) > 0 {
				batch.enqueue(name)
			}
		}
		batch.enqueue("os-gateway")
		batch.enqueue(security.MeshControlPlaneNamespace)
		state.addresses = hash
	}
	return slices.Compact(addresses)
}

func (e *executor) namespaces(ctx context.Context, batch changeSet, state *networkState) ([]core.Namespace, error) {
	var spaces []core.Namespace
	if batch.all || batch.dependencies || batch.includes("os-gateway") {
		list, err := e.kube.CoreV1().Namespaces().List(ctx, meta.ListOptions{})
		if err != nil {
			return nil, err
		}
		if list.Continue != "" || list.ResourceVersion == "" {
			return nil, fmt.Errorf("partial namespace inventory")
		}
		spaces = list.Items
		state.system = nil
		for i := range spaces {
			ns := &spaces[i]
			if isInfrastructure(ns.Name) {
				state.system = append(state.system, core.Namespace{ObjectMeta: meta.ObjectMeta{Name: ns.Name, UID: ns.UID, DeletionTimestamp: ns.DeletionTimestamp}, Status: core.NamespaceStatus{Phase: ns.Status.Phase}})
			}
		}
	} else {
		for _, name := range slices.Sorted(maps.Keys(batch.names)) {
			ns, err := e.kube.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			spaces = append(spaces, *ns)
		}
	}
	return spaces, nil
}

func (e *executor) sync(ctx context.Context, batch changeSet) (syncResult, error) {
	if err := e.verify(ctx); err != nil {
		return syncResult{}, err
	}
	// Read the completion fence before listing policies. A completion that
	// races this scan will conflict on update or be observed next time.
	cm := e.kube.CoreV1().ConfigMaps(ControlNamespace)
	current, err := cm.Get(ctx, Receipt, meta.GetOptions{})
	if err != nil {
		return syncResult{}, err
	}
	if current.DeletionTimestamp != nil || current.Annotations[InstallationKey] != string(e.Installation) || current.Annotations["revision"] != e.Revision {
		return syncResult{}, fmt.Errorf("stale receipt owner")
	}
	state := e.state
	completed := current.Annotations[completedKey] == e.Revision
	if !state.initialized || completed != state.completed || current.Data["revision"] != e.Revision || current.Data["templates"] != e.catalog.Digest {
		batch.all = true
	}
	if !batch.all && !batch.dependencies && !batch.nodes && len(batch.names) == 0 {
		return syncResult{baseline: baselineReady(state.system, current.Data), awaitingHelm: !completed}, nil
	}
	nodes, err := e.kube.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return syncResult{}, err
	}
	if nodes.ResourceVersion == "" {
		return syncResult{}, fmt.Errorf("missing node inventory version")
	}
	tunnels, err := Tunnels(nodes)
	if err != nil {
		return syncResult{}, err
	}
	hosts := state.invalidateNodes(&batch, nodes, tunnels)
	if !batch.all && !batch.dependencies && len(batch.names) == 0 {
		return syncResult{baseline: baselineReady(state.system, current.Data), awaitingHelm: !completed}, nil
	}
	spaces, err := e.namespaces(ctx, batch, &state)
	if err != nil {
		return syncResult{}, err
	}
	x, dependencyErr := e.inputs(ctx, batch, spaces)
	wide := batch.all || batch.dependencies || batch.includes("os-gateway")
	// Bind the current entry hosts before comparing dependencies. This
	// covers replacement, loss and recovery, including local Service events.
	streams := slices.ContainsFunc(spaces, func(ns core.Namespace) bool {
		return slices.ContainsFunc(x.apps[ns.Name], hasDirectPorts)
	})
	if streams {
		if wide {
			x.entryHosts, x.entryErr = e.entrySources(ctx, spaces, nodes.Items)
		} else {
			x.entryHosts, x.entryErr = e.localEntrySources(ctx, nodes.Items)
		}
	}
	if wide {
		if dependencyErr != nil {
			// Avoid missing a dependency change after the API recovers.
			state.initialized = false
			batch.all = true
		} else {
			state.changed(&batch, x, spaces)
		}
	}
	gateway := false
	if batch.includes("os-gateway") {
		gw := &meta.PartialObjectMetadata{}
		gw.SetGroupVersionKind(gatewayAPI.GroupVersion().WithKind("Gateway"))
		err = e.reader.Get(ctx, client.ObjectKey{Namespace: "os-gateway", Name: "app-gateway"}, gw)
		if err != nil && !apierrors.IsNotFound(err) && !apiMeta.IsNoMatchError(err) {
			return syncResult{}, err
		}
		gateway = err == nil && gw.DeletionTimestamp == nil
		if gateway {
			x.callers = x.gatewayCallers(spaces)
			if !streams {
				x.entryHosts, x.entryErr = e.entrySources(ctx, spaces, nodes.Items)
			}
		}
	}
	grouped, err := e.readPolicies(ctx, batch, spaces)
	if err != nil {
		return syncResult{}, err
	}
	state.completed = completed
	var entrances map[string]map[string]Entrance
	var entranceErr error
	if e.mesh != nil && slices.ContainsFunc(spaces, func(ns core.Namespace) bool { return batch.includes(ns.Name) && x.applicationSpace(&ns) }) {
		entrances, entranceErr = e.entranceCatalog(ctx, spaces)
		if entranceErr == nil {
			entranceErr = e.validateEntrances(ctx, entrances)
		}
	}
	snapshot := networkSnapshot{entrances: entrances, entranceErr: entranceErr, nodes: nodes.Items, spaces: spaces, grouped: grouped, index: x, tunnels: tunnels, hosts: hosts, gateway: gateway, dependencyErr: dependencyErr, state: state}
	result, err := e.applyBatch(ctx, batch, current, snapshot)
	if err == nil || !result.retry.empty() {
		if !wide && dependencyErr == nil {
			state.recordLocal(x, spaces, &result.pending)
		}
		e.state = state
	}
	return result, err
}

// A local read can precede the manager watch. Remember the applied view
// (including A -> B -> A transitions) without losing a gateway update.
func (s *networkState) recordLocal(x Index, spaces []core.Namespace, pending *changeSet) {
	for i := range spaces {
		ns := &spaces[i]
		value := x.dependencyFor(ns)
		if !slices.Equal(s.dependencies[ns.Name].identities, value.identities) {
			pending.enqueue("os-gateway")
		}
		s.dependencies[ns.Name] = value
	}
}

type networkSnapshot struct {
	entrances      map[string]map[string]Entrance
	entranceErr    error
	nodes          []core.Node
	spaces         []core.Namespace
	grouped        map[string]*net.NetworkPolicyList
	index          Index
	tunnels, hosts []string
	gateway        bool
	dependencyErr  error
	state          networkState
}

func (e *executor) applyBatch(ctx context.Context, batch changeSet, current *core.ConfigMap, view networkSnapshot) (syncResult, error) {
	cm := e.kube.CoreV1().ConfigMaps(ControlNamespace)
	spaces, grouped := view.spaces, view.grouped
	turn := *e
	catalog, inventory, err := e.components(current, spaces, grouped, batch)
	if err != nil {
		return syncResult{}, err
	}
	turn.catalog = catalog
	if current.Data[inventoryKey] != inventory {
		// Commit before issuing even the first replacement or prune. A
		// conflicting update or a full ConfigMap leaves the originals intact.
		if current.Data == nil {
			current.Data = make(map[string]string)
		}
		current.Data[inventoryKey] = inventory
		current.Data[inventoryHash] = digest(inventory)
		current, err = cm.Update(ctx, current, meta.UpdateOptions{})
		if err != nil {
			return syncResult{}, fmt.Errorf("persist Helm policy inventory: %w", err)
		}
	}
	status := maps.Clone(current.Data)
	if batch.all {
		status = map[string]string{"revision": e.Revision, "installation": string(e.Installation), "templates": e.catalog.Digest,
			inventoryKey: inventory, inventoryHash: current.Data[inventoryHash]}
	} else {
		for ns := range batch.names {
			delete(status, "ns."+ns)
			delete(status, "policies."+ns)
		}
	}
	var retry, pending changeSet
	var mu sync.Mutex
	var wg sync.WaitGroup
	var failures []error
	limit := make(chan struct{}, 6)
	for i := range spaces {
		ns := &spaces[i]
		if !batch.includes(ns.Name) || !active(ns) {
			continue
		}
		list := grouped[ns.Name]
		if !managed(ns) {
			if err := e.withdrawOrphans(ctx, ns, list); err != nil {
				mu.Lock()
				failures = append(failures, fmt.Errorf("withdraw %s: %w", ns.Name, err))
				status["ns."+ns.Name] = "blocked"
				retry.enqueue(ns.Name)
				mu.Unlock()
				continue
			}
			if !view.index.awaitingLabels(ns) {
				continue
			}
		}
		select {
		case limit <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return syncResult{}, ctx.Err()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			sub, end := context.WithTimeout(ctx, 20*time.Second)
			defer end()
			stable, err := turn.applySpace(sub, ns, view, list)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == errEntrancePending:
				// The restricted transport is installed. Retry this namespace
				// without reporting an inventory failure or a ready receipt.
				status["ns."+ns.Name] = "pending"
				retry.enqueue(ns.Name)
			case err != nil:
				failures = append(failures, fmt.Errorf("space %s: %w", ns.Name, err))
				status["ns."+ns.Name] = "blocked"
				retry.enqueue(ns.Name)
			case stable:
				status["ns."+ns.Name] = string(ns.UID)
				status["policies."+ns.Name] = policyRefs(ns.Name, list.Items)
			default:
				status["ns."+ns.Name] = "pending"
				pending.enqueue(ns.Name)
			}
		}()
	}
	wg.Wait()
	if !maps.Equal(current.Data, status) {
		current.Data = status
		if _, err = cm.Update(ctx, current, meta.UpdateOptions{}); err != nil {
			return syncResult{}, err
		}
	}
	return syncResult{baseline: baselineReady(view.state.system, status), awaitingHelm: !view.state.completed, retry: retry, pending: pending}, errors.Join(failures...)
}

// Scoped reads never supply an empty list for an unrelated namespace.
func (e *executor) readPolicies(ctx context.Context, batch changeSet, spaces []core.Namespace) (map[string]*net.NetworkPolicyList, error) {
	api := e.kube.NetworkingV1()
	grouped := map[string]*net.NetworkPolicyList{}
	read := func(ns string) (*net.NetworkPolicyList, error) {
		list, err := api.NetworkPolicies(ns).List(ctx, meta.ListOptions{})
		if err != nil {
			return nil, err
		}
		if list.Continue != "" || list.ResourceVersion == "" {
			return nil, fmt.Errorf("partial policy inventory")
		}
		return list, nil
	}
	if batch.all {
		all, err := read("")
		if err != nil {
			return nil, err
		}
		for i := range all.Items {
			p := &all.Items[i]
			if grouped[p.Namespace] == nil {
				grouped[p.Namespace] = &net.NetworkPolicyList{ListMeta: all.ListMeta}
			}
			grouped[p.Namespace].Items = append(grouped[p.Namespace].Items, *p)
		}
		for _, ns := range spaces {
			if grouped[ns.Name] == nil {
				grouped[ns.Name] = &net.NetworkPolicyList{ListMeta: all.ListMeta}
			}
		}
	} else {
		for _, ns := range spaces {
			if !batch.includes(ns.Name) || !active(&ns) {
				continue
			}
			list, err := read(ns.Name)
			if err != nil {
				return nil, err
			}
			grouped[ns.Name] = list
		}
	}
	return grouped, nil
}

// Record only the objects the controller owns in the underlying namespaces.
// An object's resourceVersion binds the receipt to the actual read-back spec.
func policyRefs(ns string, items []net.NetworkPolicy) string {
	var refs []string
	for i := range items {
		p := &items[i]
		if security.IsUnderLayerNamespace(ns) && p.Name != "underlayer-system-np" {
			if _, ok := required[ns+"/"+p.Name]; !ok {
				continue
			}
		}
		refs = append(refs, p.Name+"@"+string(p.UID)+"/"+p.ResourceVersion)
	}
	slices.Sort(refs)
	return strings.Join(refs, ",")
}

func (e *executor) applySpace(ctx context.Context, ns *core.Namespace, view networkSnapshot, list *net.NetworkPolicyList) (bool, error) {
	x, gateway, dependencyErr := view.index, view.gateway, view.dependencyErr
	user, owner := security.IsUserInternalNamespaces(ns.Name)
	infra := isInfrastructure(ns.Name)
	release := ns.Annotations["meta.helm.sh/release-name"]
	releaseNS := ns.Annotations["meta.helm.sh/release-namespace"]
	if infra && !security.IsUnderLayerNamespace(ns.Name) && release != "" && (release != "settings" || releaseNS != "default") {
		return false, fmt.Errorf("untrusted platform namespace %s", ns.Name)
	}
	invalidOwner := user && release == "settings" && (releaseNS != "default" || ns.Annotations["kubesphere.io/creator"] != owner)
	// A partial inventory must not revoke existing grants. A newly created
	// application namespace still needs isolation before the CRDs are ready.
	if dependencyErr != nil && slices.ContainsFunc(list.Items, func(p net.NetworkPolicy) bool {
		return p.Name == UpstreamIngress || p.Name == ProxyIngress
	}) {
		// A failed route or Service read is not proof of withdrawal.
		return false, dependencyErr
	}
	unknownApp := dependencyErr != nil && !infra && !user
	if (dependencyErr != nil && ns.Name == "os-gateway" && gateway) || (unknownApp && len(list.Items) > 0) {
		return false, dependencyErr
	}
	if unknownApp || invalidOwner || !infra && !x.verified(ns) {
		plan, err := e.catalog.Plan(Inputs{Namespace: ns, Isolate: true}, e.Installation)
		if err != nil {
			return false, err
		}
		stable, err := plan.apply(ctx, e.kube, list)
		if err != nil || unknownApp {
			return false, errors.Join(err, dependencyErr)
		}
		if user && ns.Labels[security.NamespaceOwnerLabel] != "" && ns.Labels[security.NamespaceOwnerLabel] != owner {
			return false, fmt.Errorf("tenant owner mismatch")
		}
		if stable {
			return false, fmt.Errorf("waiting for verified application or tenant identity")
		}
		return false, nil
	}
	in, err := x.For(ns)
	if err != nil {
		return false, err
	}
	if len(in.direct) > 0 && len(list.Items) > 0 && access.RetryableAPIError(x.entryErr) {
		return false, x.entryErr
	}
	in.Gateway = gateway
	if ns.Name == "os-gateway" && gateway {
		if x.entryErr != nil {
			return false, x.entryErr
		}
		in.EntryHosts = x.entryHosts
	}
	in.Callers = x.callers
	in.Tunnels = view.tunnels
	in.NodeHosts = view.hosts
	in.JWKS = e.JWKS
	if ns.Name == "os-framework" {
		in.JWKS, err = e.jwksPort(ctx)
		if err != nil {
			return false, err
		}
	}
	var wizardErr error
	if ns.Name == e.WizardNamespace && strings.HasPrefix(ns.Name, "user-space-") && e.mesh != nil {
		in.wizard, wizardErr = e.wizardEntry(ctx, ns, view.nodes, list)
		if access.RetryableAPIError(wizardErr) && len(list.Items) > 0 {
			return false, wizardErr
		}
	}
	plan, err := e.catalog.Plan(in, e.Installation)
	if err != nil {
		return false, err
	}
	var entranceErr error
	ready := true
	if e.mesh != nil && x.applicationSpace(ns) && plan.policies["mesh-inbound"] != nil {
		listeners := view.entrances[ns.Name]
		pending := x.pendingEntrance(ns)
		ready, entranceErr = len(in.Routes) == 0 && !pending, view.entranceErr
		if entranceErr == nil && listeners != nil {
			ready, entranceErr = e.reconcileEntrances(ctx, ns, listeners, in.Routes, view.hosts)
		}
		if len(list.Items) > 0 && (access.RetryableAPIError(entranceErr) || errors.Is(entranceErr, errPartialEntrance)) {
			return false, entranceErr
		}
		if pending || len(in.Routes) > 0 || len(listeners) > 0 {
			// Legacy ingress must never admit a replica without its proxy.
			for _, p := range plan.policies {
				if p.Name != "mesh-inbound" && p.Name != UpstreamIngress && p.Name != ProxyIngress && !isDirect(p) {
					p.Spec.Ingress = nil
				}
			}
		}
		if !ready || pending {
			restrictEntrance(plan.policies["mesh-inbound"])
		}
	}
	stable, err := plan.apply(ctx, e.kube, list)
	if !ready && err == nil && stable {
		if entranceErr != nil {
			return false, entranceErr
		}
		if view.entrances[ns.Name] != nil {
			return false, nil
		}
	}
	if len(in.direct) > 0 && x.entryErr != nil {
		return false, errors.Join(err, x.entryErr)
	}
	return stable && wizardErr == nil, errors.Join(err, wizardErr)
}
