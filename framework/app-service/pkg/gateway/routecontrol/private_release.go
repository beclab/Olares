package routecontrol

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/sharedreceiver"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	strict "sigs.k8s.io/json"
)

func reportMatches(cm *core.ConfigMap, pin types.UID, p *core.Pod, receipt *PrivateReceipt, account types.UID) bool {
	process := runningID(p.Status.InitContainerStatuses, "olares-mesh-receiver")
	proxy := runningID(p.Status.InitContainerStatuses, "linkerd-proxy")
	if process == "" || proxy == "" || cm.UID == "" || cm.DeletionTimestamp != nil || cm.Annotations[sharedInstall] != string(pin) ||
		cm.Labels[receiverLabel] != "true" ||
		cm.Data["pod"] != string(p.UID) || cm.Data["namespace"] != p.Namespace || cm.Data["proxy"] != proxy ||
		cm.Data["process"] != process || cm.Data["config"] != string(receipt.Config) ||
		cm.Data["digest"] != fmt.Sprintf("%x", receipt.Digest) || cm.Data["account"] != string(account) ||
		cm.Data["until"] != receipt.Until.Format(time.RFC3339) {
		return false
	}
	receipt.Processes[p.UID], receipt.Proxies[p.UID] = process, proxy
	return true
}

// Older receipts can carry an empty level. Enrollment and publication must
// interpret the same receipt identically, including during an upgrade.
func decodePrivateBinding(raw string) (EntryBinding, error) {
	var b EntryBinding
	if issues, err := strict.UnmarshalStrict([]byte(raw), &b); err != nil || len(issues) != 0 {
		return EntryBinding{}, errPrivateRelease
	}
	b.AuthLevel = entranceAuthLevel(b.AuthLevel)
	return b, nil
}

// The executor writes only the mounted listener. The gateway independently
// rebuilds it and compares every process and endpoint before publishing.
func privatePlan(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, pin, keys types.UID, stage bool) (entryPlan, error) {
	reject := func() (entryPlan, error) { return entryPlan{}, errPrivateRelease }
	var ns core.Namespace
	var approvals core.ConfigMap
	if pin == "" || r.UID == "" || c.Get(ctx, client.ObjectKey{Name: r.Namespace}, &ns) != nil ||
		ns.Annotations[sharedInstall] != string(pin) || ns.Labels[entryNamespaceLabel] != "true" ||
		c.Get(ctx, client.ObjectKey{Namespace: entryControl, Name: PrivatePrefix + r.Namespace}, &approvals) != nil ||
		approvals.UID == "" || approvals.DeletionTimestamp != nil || approvals.Annotations[sharedInstall] != string(pin) ||
		approvals.Annotations[keysPin] != string(keys) || approvals.Annotations[namespacePin] != string(ns.UID) ||
		approvals.Data["registry."+r.Name] != string(r.UID) {
		return reject()
	}
	b, err := decodePrivateBinding(approvals.Data[string(r.UID)])
	if err != nil || b.NamespaceUID != ns.UID || b.Backend.Manager == "" || b.Backend.Application == "" {
		return reject()
	}
	m, declared, err := privateManager(ctx, c, &ns)
	if err != nil || m.UID != b.Backend.Manager || ns.Annotations[managerPin] != string(m.UID) || !approvedPrivate(&approvals, b) ||
		verifyEntryGrant(ctx, c, ns.Name, b.GrantUID) != nil {
		return reject()
	}
	var a app.Application
	var source core.Service
	var account core.ServiceAccount
	if c.Get(ctx, client.ObjectKey{Name: m.Name}, &a) != nil || a.UID != b.Backend.Application ||
		!b.matchesSharedIdentity(&a) ||
		c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: r.Spec.Upstream.ServiceName}, &source) != nil || !releaseObject(&source, a.Spec.Name) ||
		c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: b.AccountName}, &account) != nil || account.UID != b.Backend.Account ||
		account.DeletionTimestamp != nil || source.UID != b.ServiceUID || a.DeletionTimestamp != nil || a.Spec.Namespace != ns.Name ||
		a.Spec.Owner != b.Owner || a.Spec.Name != m.Spec.AppName || a.Spec.IsSysApp || !appcfg.IsShared(&a) {
		return reject()
	}
	index := -1
	for i, e := range a.Spec.Entrances {
		if gateway.ResourceNameForEntranceApp(a.Spec.Appid, e.Name) != r.Name {
			continue
		}
		if !declaredEntrance(declared, &a, e) || entranceAuthLevel(e.AuthLevel) != b.AuthLevel ||
			e.Host != source.Name || e.Port != r.Spec.Upstream.Port || r.Spec.Upstream.PortName != "" {
			return reject()
		}
		index = i
	}
	if index < 0 {
		return reject()
	}
	if b.AuthLevel == "public" || b.AuthLevel == "internal" {
		return sharedApplicationPlan(ctx, c, &ns, r, &a, &source, b, index)
	}
	closed, err := sharedreceiver.Bootstrap(&source, r.Spec.Upstream.Port, b.Backend.Listener.Port, privatePort, m.UID, account.Name)
	if err != nil {
		return reject()
	}
	var cfg core.ConfigMap
	var svc core.Service
	for _, o := range []client.Object{&cfg, &svc} {
		if c.Get(ctx, client.ObjectKeyFromObject(&closed.Config), o) != nil || o.GetUID() == "" || o.GetDeletionTimestamp() != nil ||
			o.GetAnnotations()[sharedInstall] != string(pin) || o.GetAnnotations()[access.Group+"/manager"] != string(m.UID) ||
			len(o.GetOwnerReferences()) != 1 || o.GetOwnerReferences()[0].UID != source.UID {
			return reject()
		}
	}
	if !maps.Equal(svc.Spec.Selector, source.Spec.Selector) || cfg.Data["bootstrap.json"] != closed.Config.Data["bootstrap.json"] ||
		len(cfg.BinaryData) > 0 {
		return reject()
	}
	now := time.Now().UTC()
	until, _ := time.Parse(time.RFC3339, cfg.Annotations[leaseAnnotation])
	if stage && until.Before(now.Add(time.Minute)) {
		until = now.Truncate(time.Second).Add(3 * time.Minute)
	}
	if !until.After(now) || until.After(now.Add(3*time.Minute)) {
		return reject()
	}
	projection, err := readProjection(ctx, c, keys, pin)
	if err != nil || !ownedProjection(projection, pin) {
		return reject()
	}
	jwks, err := checkProjection(projection, projection.Data["jwks"], now, until)
	if err != nil {
		return reject()
	}
	viewers, err := gateway.ListViewerTenants(ctx, c)
	if err != nil {
		return reject()
	}
	candidate, err := b.PreparePrivate(now, until, r, &a, &source, &account, viewers, privatePort, jwks)
	if err != nil {
		return reject()
	}
	desired := candidate.Receiver.Config.Data
	if err = isolatedReceiver(ctx, c, &source, ns.UID, pin); err != nil {
		return reject()
	}
	if stage {
		if !maps.Equal(cfg.Data, desired) || cfg.Annotations[leaseAnnotation] != until.Format(time.RFC3339) {
			cfg.Data = desired
			cfg.Annotations[leaseAnnotation] = until.Format(time.RFC3339)
			return entryPlan{}, c.Update(ctx, &cfg)
		}
		return entryPlan{}, nil
	}
	if !maps.Equal(cfg.Data, desired) || entryGatewayReady(ctx, c, true) != nil {
		return reject()
	}
	if uid, err := readyReceiver(ctx, c, authNamespace, authBackend, 9091); err != nil || uid != b.AuthUID {
		return reject()
	}
	receipt := PrivateReceipt{Service: svc.UID, Config: cfg.UID, Until: until, Digest: sha256.Sum256([]byte(desired["listener.json"])), Processes: map[types.UID]string{}, Proxies: map[types.UID]string{}}
	var pods core.PodList
	if c.List(ctx, &pods, client.InNamespace(ns.Name), client.MatchingLabels(svc.Spec.Selector)) != nil || pods.Continue != "" {
		return reject()
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		var selector map[string]string
		uid, err := backendController(ctx, c, pod, &ns, a.Spec.Name, &selector)
		var report core.ConfigMap
		if err != nil || uid != b.Backend.Controller ||
			c.Get(ctx, client.ObjectKey{Namespace: entryControl, Name: "report-" + string(pod.UID)}, &report) != nil ||
			!reportMatches(&report, pin, pod, &receipt, account.UID) {
			return reject()
		}
	}
	if err = candidate.VerifyEndpoints(ctx, c, receipt, time.Now()); err != nil {
		return reject()
	}
	return candidate.plan, nil
}

// Withdraw business and verification routes before dropping their policies.
func pruneViewers(ctx context.Context, c client.Client, r *srr.SharedRouteRegistry, keep map[string]struct{}) error {
	for _, kind := range []string{"HTTPRoute", "SecurityPolicy"} {
		list := &unstructured.UnstructuredList{}
		gv := gatewayGVK.GroupVersion()
		if kind == "SecurityPolicy" {
			gv = securityPolicyGVK.GroupVersion()
		}
		list.SetGroupVersionKind(gv.WithKind(kind + "List"))
		if err := c.List(ctx, list, client.InNamespace(r.Namespace), client.MatchingLabels{entryLabel: string(r.UID)}); err != nil {
			return err
		}
		removed := false
		for i := range list.Items {
			o := &list.Items[i]
			if _, ok := keep[kind+"/"+o.GetName()]; ok {
				continue
			}
			removed = true
			if !meta.IsControlledBy(o, r) {
				return errPrivateRelease
			}
			uid, rv := o.GetUID(), o.GetResourceVersion()
			if uid == "" || rv == "" {
				return errPrivateRelease
			}
			if err := client.IgnoreNotFound(c.Delete(ctx, o, client.Preconditions{UID: &uid, ResourceVersion: &rv})); err != nil {
				return err
			}
		}
		if kind == "HTTPRoute" && removed {
			return errPrivateRelease
		}
	}
	return nil
}

func reconcileApplication(ctx context.Context, c client.Client, ns *core.Namespace, r *srr.SharedRouteRegistry) (reconcile.Result, error) {
	observation := &entryObservation{Client: c}
	var p entryPlan
	var err error
	if appcfg.IsShared(ns) {
		p, err = privatePlan(ctx, observation, r, types.UID(os.Getenv("TRAFFIC_GUARD_UID")), types.UID(os.Getenv(privateKeyEnv)), false)
	} else {
		p, err = applicationPlan(ctx, observation, ns, r)
	}
	// Only a complete observation can authorize publication or withdrawal.
	if observation.retry != nil {
		return reconcile.Result{}, observation.retry
	}
	if access.RetryableAPIError(err) {
		return reconcile.Result{}, err
	}
	result := ReconcileResult{Status: meta.ConditionFalse, Reason: "AwaitingReceiver", Message: "Waiting for verified listener"}
	retry := reconcile.Result{RequeueAfter: 10 * time.Second}
	if stale := pruneViewers(ctx, observation, r, desiredEntryNames(p)); stale != nil {
		return reconcile.Result{}, stale
	}
	if err == nil {
		ready := true
		for _, set := range p.sets() {
			ok, err := publishEntry(ctx, observation, set)
			if err != nil {
				return reconcile.Result{}, err
			}
			ready = ready && ok
		}
		if ready {
			result = ReconcileResult{Status: meta.ConditionTrue, Reason: ReasonReconciled, Message: "All receiver endpoints verified", HTTPRouteName: r.Name}
		}
	}
	return retry, UpdateSRRStatus(ctx, c, r, result)
}

// Public and internal entrances still require a verified backend and per-viewer
// gateway policy. They must never inherit a private receiver registration.
func sharedApplicationPlan(ctx context.Context, c client.Client, ns *core.Namespace, r *srr.SharedRouteRegistry, a *app.Application, svc *core.Service, b EntryBinding, index int) (entryPlan, error) {
	bad := func() (entryPlan, error) { return entryPlan{}, errPrivateRelease }
	if (b.AuthLevel != "public" && b.AuthLevel != "internal") || r.Spec.EntranceClass != srr.EntranceClassApplication ||
		r.Spec.RouteMode != srr.RouteModeGateway || r.UID == "" || r.DeletionTimestamp != nil || r.Generation != b.Generation ||
		!meta.IsControlledBy(r, a) || len(r.OwnerReferences) != 1 || r.Name != b.Registry ||
		r.Annotations["gateway.olares.io/extauth-user"] != b.Owner ||
		r.Spec.Upstream.ServiceNamespace != "" && r.Spec.Upstream.ServiceNamespace != ns.Name ||
		!sharedBrowserService(svc) {
		return bad()
	}
	if err := bindSharedEndpoints(ctx, c, svc, r, a, ns, &b); err != nil {
		return bad()
	}
	if uid, err := readyReceiver(ctx, c, authNamespace, authBackend, 9091); err != nil || uid != b.AuthUID || entryGatewayReady(ctx, c, true) != nil {
		return bad()
	}
	viewers, err := gateway.ListViewerTenants(ctx, c)
	if err != nil {
		return bad()
	}
	hosts, routes, err := gateway.SharedViewerAuthorities(a, index, viewers)
	if err != nil || !gateway.HostSetsEqual(hosts, r.Spec.HostPatterns) {
		return bad()
	}
	eligible := routes[:0]
	for _, route := range routes {
		if route.Viewer.Active && !route.Viewer.Ephemeral {
			eligible = append(eligible, route)
		}
	}
	plan, err := compileViewerSets(r, b, eligible, nil)
	if err != nil || len(desiredEntryNames(plan)) != 3*len(eligible) {
		return bad()
	}
	return plan, nil
}
