package network

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	route "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	admission "k8s.io/api/admissionregistration/v1"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const Receipt = "traffic-policy-status"
const Guard = "olares-network-writer"

type Identity struct {
	Installation, Account types.UID
	Revision              string
	HelmInstaller         string
	JWKS                  int32
}
type executor struct {
	Identity
	catalog *Catalog
	kube    kubernetes.Interface
	reader  client.Reader
}

func Run(ctx context.Context, cfg *rest.Config, id Identity, probeAddress string) error {
	if id.Installation == "" || id.Account == "" || id.Revision == "" || id.HelmInstaller == "" || id.JWKS <= 0 || id.JWKS > 65535 {
		return fmt.Errorf("invalid executor configuration")
	}
	c, err := Load()
	if err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{app.AddToScheme, route.AddToScheme} {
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
	e := executor{id, c, k, r}
	// No inventory is acknowledged until the API server rejects the executor's
	// own invalid dry run. This also catches disabled admission plugins.
	probe := &net.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "olares-guard-probe", Namespace: ControlNamespace}}
	_, err = k.NetworkingV1().NetworkPolicies(probe.Namespace).Create(ctx, probe, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
	if err == nil {
		return fmt.Errorf("write guard accepted an invalid policy")
	}
	if !apierrors.IsForbidden(err) || !strings.Contains(err.Error(), Guard) {
		return fmt.Errorf("write guard not active: %w", err)
	}
	ready := &readiness{}
	server := &http.Server{Addr: probeAddress, Handler: ready, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second}
	defer server.Close()
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.ListenAndServe() }()

	events := make(chan struct{}, 1)
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	for _, resource := range []schema.GroupVersionResource{
		core.SchemeGroupVersion.WithResource("namespaces"), core.SchemeGroupVersion.WithResource("nodes"),
		core.SchemeGroupVersion.WithResource("services"), net.SchemeGroupVersion.WithResource("networkpolicies"),
		app.GroupVersion.WithResource("applications"), app.GroupVersion.WithResource("applicationmanagers"),
		route.GroupVersion.WithResource("sharedrouteregistries"), gatewayAPI,
	} {
		go observe(run, m.Resource(resource), events)
	}
	go observe(run, m.Resource(endpointSlices).Namespace("os-framework"), events)
	for ctx.Err() == nil {
		attempt, end := context.WithTimeout(ctx, syncTimeout)
		result, err := e.sync(attempt)
		ready.set(result.baseline && attempt.Err() == nil)
		end()
		delay := resyncInterval
		if err != nil {
			klog.ErrorS(err, "Network inventory blocked")
			delay = 5 * time.Second
		} else if result.awaitingHelm && result.complete {
			delay = 3 * time.Second
		} else if !result.complete {
			delay = 300 * time.Millisecond
		}
		select {
		case err := <-serverErr:
			return fmt.Errorf("serve readiness: %w", err)
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		case <-events:
			select {
			case <-time.After(250 * time.Millisecond):
			case <-ctx.Done():
				return nil
			}
		}
	}
	return nil
}

var gatewayAPI = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}

// Watches are hints. Any event, reconnect or periodic tick triggers a fresh
// complete read; an incomplete list is never interpreted as deletion.
func observe(ctx context.Context, r metadata.ResourceInterface, events chan<- struct{}) {
	signal := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	for ctx.Err() == nil {
		w, err := r.Watch(ctx, meta.ListOptions{TimeoutSeconds: ptr.To(int64(300))})
		if err == nil {
			signal()
			for event := range w.ResultChan() {
				if event.Type == watch.Error {
					break
				}
				signal()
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
	receipt, err := e.kube.CoreV1().ConfigMaps(ControlNamespace).Get(ctx, Receipt, meta.GetOptions{})
	if err != nil {
		return err
	}
	if receipt.DeletionTimestamp != nil || receipt.Annotations[InstallationKey] != string(e.Installation) || receipt.Annotations["revision"] != e.Revision {
		return fmt.Errorf("stale executor revision")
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
		return len(p.Spec.Validations) == 3 && len(r.ResourceNames) == 0 && slices.Equal(r.APIGroups, []string{""}) &&
			slices.Equal(r.APIVersions, []string{"v1"}) && slices.Equal(r.Resources, []string{"pods", "pods/ephemeralcontainers"}) &&
			slices.Equal(r.Operations, []admission.OperationType{admission.Create, admission.Update}) &&
			writerPolicyDigest(p, sa, installer) == "6cd637575897fec09e57931a5d4d3ce4103250d14fe9c9694f4a40dcf27965ef"
	}
	return p.Name == Guard && len(p.Spec.Validations) == 1 && len(r.ResourceNames) == 0 && slices.Equal(r.APIGroups, []string{"networking.k8s.io"}) && slices.Equal(r.APIVersions, []string{"v1"}) && slices.Equal(r.Resources, []string{"networkpolicies"}) && slices.Equal(r.Operations, []admission.OperationType{admission.Create, admission.Update, admission.Delete}) && writerPolicyDigest(p, sa, installer) == "43ef2a3c9ce9eeb9964acd5158e3e65d801666f35ceb0be40097300f56810183"
}
func emptySelector(s *meta.LabelSelector) bool {
	return s == nil || len(s.MatchLabels)+len(s.MatchExpressions) == 0
}

func (e *executor) inputs(ctx context.Context) (Index, error) {
	var apps app.ApplicationList
	var mgrs app.ApplicationManagerList
	var routes route.SharedRouteRegistryList
	for _, l := range []client.ObjectList{&apps, &mgrs, &routes} {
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
	services, err := e.kube.CoreV1().Services("").List(ctx, meta.ListOptions{})
	if err != nil {
		return Index{}, err
	}
	if services.Continue != "" || services.ResourceVersion == "" {
		return Index{}, fmt.Errorf("partial service list")
	}
	return BuildIndex(apps.Items, mgrs.Items, routes.Items, services.Items), nil
}

func (e *executor) sync(ctx context.Context) (syncResult, error) {
	if err := e.verify(ctx); err != nil {
		return syncResult{}, err
	}
	spaces, err := e.kube.CoreV1().Namespaces().List(ctx, meta.ListOptions{})
	if err != nil {
		return syncResult{}, err
	}
	if spaces.ResourceVersion == "" || spaces.Continue != "" {
		return syncResult{}, fmt.Errorf("partial namespace inventory")
	}
	nodes, err := e.kube.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return syncResult{}, err
	}
	tunnels, err := Tunnels(nodes)
	if err != nil {
		return syncResult{}, err
	}
	x, dependencyErr := e.inputs(ctx)
	gw := &meta.PartialObjectMetadata{}
	gw.SetGroupVersionKind(gatewayAPI.GroupVersion().WithKind("Gateway"))
	err = e.reader.Get(ctx, client.ObjectKey{Namespace: "os-gateway", Name: "app-gateway"}, gw)
	if err != nil && !apierrors.IsNotFound(err) && !apiMeta.IsNoMatchError(err) {
		return syncResult{}, err
	}
	gateway := err == nil && gw.DeletionTimestamp == nil
	if gateway {
		x.entryHosts, x.entryErr = e.entrySources(ctx, spaces.Items, nodes.Items)
	}
	return e.applyAll(ctx, spaces.Items, x, tunnels, gateway, dependencyErr)
}

func (e *executor) applyAll(ctx context.Context, spaces []core.Namespace, x Index, tunnels []string, gateway bool, dependencyErr error) (syncResult, error) {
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
	// Take one complete policy snapshot for this turn. Check live namespace
	// identity immediately before writes and fence updates/deletes by version.
	all, err := e.kube.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
	if err != nil {
		return syncResult{}, err
	}
	if all.Continue != "" || all.ResourceVersion == "" {
		return syncResult{}, fmt.Errorf("partial policy inventory")
	}
	grouped := make(map[string][]net.NetworkPolicy)
	for i := range all.Items {
		p := &all.Items[i]
		grouped[p.Namespace] = append(grouped[p.Namespace], *p)
	}
	x.callers = x.gatewayCallers(spaces)
	turn := *e
	catalog, inventory, err := e.components(current, spaces, grouped)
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
	status := map[string]string{"revision": e.Revision, "installation": string(e.Installation), "templates": e.catalog.Digest,
		inventoryKey: inventory, inventoryHash: current.Data[inventoryHash]}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var failures []error
	complete := true
	limit := make(chan struct{}, 6)
	for i := range spaces {
		ns := &spaces[i]
		if !active(ns) {
			continue
		}
		list := &net.NetworkPolicyList{ListMeta: all.ListMeta, Items: grouped[ns.Name]}
		if !managed(ns) {
			if err := e.withdrawOrphans(ctx, ns, list); err != nil {
				mu.Lock()
				failures = append(failures, fmt.Errorf("withdraw %s: %w", ns.Name, err))
				status["ns."+ns.Name] = "blocked"
				mu.Unlock()
				continue
			}
			if !x.awaitingLabels(ns) {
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
			stable, err := turn.applySpace(sub, ns, x, tunnels, gateway, dependencyErr, list)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				failures = append(failures, fmt.Errorf("space %s: %w", ns.Name, err))
				status["ns."+ns.Name] = "blocked"
			case stable:
				status["ns."+ns.Name] = string(ns.UID)
				status["policies."+ns.Name] = policyRefs(ns.Name, list.Items)
			default:
				complete = false
				status["ns."+ns.Name] = "pending"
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
	return syncResult{baseline: baselineReady(spaces, status), complete: complete, awaitingHelm: current.Annotations[completedKey] != e.Revision}, errors.Join(failures...)
}

// Record only the objects the controller owns in the underlying namespaces.
// An object's resourceVersion binds the receipt to the actual read-back spec.
func policyRefs(ns string, items []net.NetworkPolicy) string {
	var refs []string
	for i := range items {
		p := &items[i]
		if security.IsUnderLayerNamespace(ns) && p.Name != "underlayer-system-np" {
			continue
		}
		refs = append(refs, p.Name+"@"+string(p.UID)+"/"+p.ResourceVersion)
	}
	slices.Sort(refs)
	return strings.Join(refs, ",")
}

func (e *executor) applySpace(ctx context.Context, ns *core.Namespace, x Index, tunnels []string, gateway bool, dependencyErr error, list *net.NetworkPolicyList) (bool, error) {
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
	in.Gateway = gateway
	if ns.Name == "os-gateway" && gateway {
		if x.entryErr != nil {
			return false, x.entryErr
		}
		in.EntryHosts = x.entryHosts
	}
	in.Callers = x.callers
	in.Tunnels = tunnels
	in.JWKS = e.JWKS
	if ns.Name == "os-framework" {
		in.JWKS, err = e.jwksPort(ctx)
		if err != nil {
			return false, err
		}
	}
	plan, err := e.catalog.Plan(in, e.Installation)
	if err != nil {
		return false, err
	}
	return plan.apply(ctx, e.kube, list)
}
