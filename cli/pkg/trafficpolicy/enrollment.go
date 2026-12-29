package trafficpolicy

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/chart"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

const (
	peerKey      = "access.olares.io/network-role"
	registrar    = "access-registrar"
	registrarUID = "access.olares.io/registrar-uid"
	ownerUID     = "access.olares.io/owner-uid"
	namespaceUID = "access.olares.io/namespace-uid"
	entryNode    = "access.olares.io/entry-node-uid"
	entryHosts   = "access.olares.io/entry-hosts"
	framework    = "os-framework"
)

var users = schema.GroupVersionResource{Group: "iam.kubesphere.io", Version: "v1alpha2", Resource: "users"}

func (r *Rollout) Configure(ctx context.Context, k kubernetes.Interface, d dynamic.Interface, ch *chart.Chart, user, ip string) (string, error) {
	if r.uid == "" || len(validation.IsDNS1123Label("user-system-"+user)) != 0 || user == "" {
		return "", fmt.Errorf("invalid installer account")
	}
	r.l4 = ch.Metadata.Annotations["access.olares.io/l4-image"]
	for _, f := range ch.Files {
		if f.Name == "grants.json" {
			r.bundle = f.Data
		}
	}
	if r.l4 == "" {
		return "", fmt.Errorf("missing proxy image")
	}
	if len(r.bundle) == 0 || fmt.Sprintf("%x", sha256.Sum256(r.bundle)) != ch.Metadata.Annotations["access.olares.io/bundle"] {
		return "", fmt.Errorf("unverified entry package")
	}
	review, err := k.AuthenticationV1().SelfSubjectReviews().Create(ctx, &auth.SelfSubjectReview{}, meta.CreateOptions{})
	if err != nil {
		return "", err
	}
	principal := review.Status.UserInfo
	if principal.Username == "" || strings.ContainsAny(principal.Username+principal.UID, "|\r\n") {
		return "", fmt.Errorf("missing installer identity")
	}
	o, err := d.Resource(users).Get(ctx, user, meta.GetOptions{})
	if err != nil {
		return "", err
	}
	a := o.GetAnnotations()
	if o.GetUID() == "" || o.GetDeletionTimestamp() != nil || a["meta.helm.sh/release-name"] != "account" || a["meta.helm.sh/release-namespace"] != "default" || a["bytetrade.io/owner-role"] != "owner" {
		return "", fmt.Errorf("unverified initial account")
	}
	r.activated = a["bytetrade.io/wizard-status"] == "completed"
	nodes, err := k.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if err != nil {
		return "", err
	}
	node, err := managementNode(nodes, ip)
	if err != nil {
		return "", err
	}
	r.wizard = nil
	if !r.activated {
		r.wizard, err = wizardTarget(nodes, ip)
		if err != nil {
			return "", err
		}
	}
	r.owner = o.GetUID()
	r.userSpace = "user-space-" + user
	accounts := k.CoreV1().ServiceAccounts(Namespace)
	sa, err := accounts.Get(ctx, registrar, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		sa, err = accounts.Create(ctx, &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Namespace: Namespace, Name: registrar, Annotations: map[string]string{installation: string(r.uid), bootstrapOwner: Name}}, AutomountServiceAccountToken: ptr.To(false)}, meta.CreateOptions{})
	}
	if err != nil {
		return "", err
	}
	if !ownedIdentity(sa) || sa.Annotations[installation] != string(r.uid) || ptr.Deref(sa.AutomountServiceAccountToken, true) {
		return "", fmt.Errorf("untrusted registrar")
	}
	control, err := k.CoreV1().Namespaces().Get(ctx, Namespace, meta.GetOptions{})
	if err != nil {
		return "", err
	}
	if control.UID != r.uid || control.Annotations[executorUID] != string(r.account) || control.DeletionTimestamp != nil {
		return "", fmt.Errorf("control identity changed")
	}
	// DNS consumes the address, but node identity survives a DHCP change.
	if control.Annotations[entryNode] == "" && control.Annotations[entryHosts] != "" && control.Annotations[entryHosts] != ip {
		return "", fmt.Errorf("cannot verify previous entry node")
	}
	changed := control.Annotations[entryHosts] != ip
	control.Annotations[entryHosts] = ip
	for key, value := range map[string]string{registrarUID: string(sa.UID), entryNode: string(node.UID)} {
		if prior := control.Annotations[key]; prior != "" && prior != value {
			return "", fmt.Errorf("conflicting installer identity")
		}
		if control.Annotations[key] == "" {
			control.Annotations[key] = value
			changed = true
		}
	}
	if changed {
		if _, err = k.CoreV1().Namespaces().Update(ctx, control, meta.UpdateOptions{}); err != nil {
			return "", err
		}
	}
	return principal.Username + "|" + principal.UID, nil
}

func (r *Rollout) role(ctx context.Context, k kubernetes.Interface, ns, name string) error {
	api := k.RbacV1().RoleBindings(ns)
	want := &rbac.RoleBinding{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns, Annotations: map[string]string{installation: string(r.uid)}}, RoleRef: rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: name}, Subjects: []rbac.Subject{{Kind: "ServiceAccount", Name: Name, Namespace: Namespace}}}
	live, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		live, err = api.Create(ctx, want, meta.CreateOptions{})
	}
	if err != nil {
		return err
	}
	if live.DeletionTimestamp != nil || live.Annotations[installation] != string(r.uid) || live.RoleRef != want.RoleRef || !slices.Equal(live.Subjects, want.Subjects) {
		return fmt.Errorf("foreign %s binding in %s", name, ns)
	}
	return nil
}

func (r *Rollout) scopeSpace(ctx context.Context, k kubernetes.Interface, name, owner string, peer bool) error {
	api := k.CoreV1().Namespaces()
	ns, err := api.Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	fromSettings := ns.Annotations["meta.helm.sh/release-name"] == "settings" && ns.Annotations["meta.helm.sh/release-namespace"] == "default"
	trustedTenant := owner != "" && r.upgrade && r.tenants[name] != "" && name != r.userSpace
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || (!fromSettings && !trustedTenant) || ns.Labels["bytetrade.io/ns-owner"] != owner || owner != "" && (ns.Name != "user-space-"+owner || !trustedTenant && ns.Annotations["kubesphere.io/creator"] != owner || ns.Labels["bytetrade.io/ns-type"] != "user-space") {
		return fmt.Errorf("unexpected settings namespace %s", name)
	}
	role := ""
	if peer {
		role = "peer"
	}
	if ns.Annotations[installation] != "" || ns.Labels[scope] != "" {
		if ns.Annotations[installation] != string(r.uid) || ns.Labels[scope] != string(ns.UID) || ns.Annotations[peerKey] != role {
			return fmt.Errorf("namespace identity changed: %s", name)
		}
	} else if peer {
		ns.Annotations[installation] = string(r.uid)
		ns.Annotations[peerKey] = role
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		ns.Labels[scope] = string(ns.UID)
		if _, err = api.Update(ctx, ns, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	r.sources[name] = ns.UID
	if err = r.role(ctx, k, name, "olares-mesh-observer"); err != nil {
		return err
	}
	if name == framework || name == "os-protected" {
		return r.role(ctx, k, name, "olares-mesh-writer")
	}
	return nil
}
func (r *Rollout) record(ctx context.Context, k kubernetes.Interface, name string, labels, data map[string]string) error {
	api := k.CoreV1().ConfigMaps(Namespace)
	if labels == nil {
		labels = map[string]string{}
	}
	labels[installation] = string(r.uid)
	live, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		live, err = api.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: Namespace, Annotations: labels}, Data: data}, meta.CreateOptions{})
	}
	if err != nil {
		return err
	}
	if live.DeletionTimestamp != nil || data != nil && !maps.Equal(data, live.Data) {
		return fmt.Errorf("conflicting registration %s", name)
	}
	for key, value := range labels {
		if live.Annotations[key] != value {
			return fmt.Errorf("changed registration %s", name)
		}
	}
	return nil
}

func managementNode(nodes *core.NodeList, ip string) (*core.Node, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() {
		return nil, fmt.Errorf("invalid management address")
	}
	var found *core.Node
	for i := range nodes.Items {
		n := &nodes.Items[i]
		if n.UID == "" || n.DeletionTimestamp != nil || !slices.ContainsFunc(n.Status.Addresses, func(a core.NodeAddress) bool { return a.Type == core.NodeInternalIP && a.Address == ip }) {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("ambiguous management address")
		}
		found = n
	}
	if found == nil {
		return nil, fmt.Errorf("no verified local management network")
	}
	return found, nil
}

func wizardTarget(nodes *core.NodeList, ip string) (*Bootstrap, error) {
	n, err := managementNode(nodes, ip)
	if err != nil {
		return nil, err
	}
	p, err := netip.ParsePrefix(n.Annotations["projectcalico.org/IPv4Address"])
	if err != nil || p.Addr().String() != ip {
		return nil, fmt.Errorf("no verified Calico management address")
	}
	return &Bootstrap{Node: n.Name, Pin: string(n.UID) + "@" + p.String()}, nil
}

// WizardHostOnly indicates that activation requires a connection from the node.
func (r *Rollout) WizardHostOnly() bool {
	if r.wizard == nil {
		return false
	}
	_, raw, _ := strings.Cut(r.wizard.Pin, "@")
	p, err := netip.ParsePrefix(raw)
	return err != nil || !p.Addr().IsPrivate() || p.Bits() < 16 || p.Bits() > 30
}

func (r *Rollout) Start(ctx context.Context, k kubernetes.Interface, user string) error {
	if r.owner == "" {
		return fmt.Errorf("missing account identity")
	}
	if err := waitReady(ctx, time.Minute, "network admission", func(ctx context.Context) error { return guarded(ctx, k) }); err != nil {
		return err
	}
	r.guarded = true
	defer func() { r.guarded = false }()
	cm, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, "shared-user-auth-jwks", meta.GetOptions{})
	if err != nil {
		return err
	}
	if cm.UID == "" || cm.DeletionTimestamp != nil || cm.Annotations["access.olares.io/installation"] != string(r.uid) || cm.Annotations["access.olares.io/receiver-image"] != r.image {
		return fmt.Errorf("unverified key projection")
	}
	r.key = cm.UID
	r.sources = map[string]types.UID{}
	if r.userSpace != "user-space-"+user {
		return fmt.Errorf("owner changed during handoff")
	}
	if err := r.Transfer(ctx, k, Namespace, Plan{UID: r.uid, State: 2}); err != nil {
		return err
	}
	if err := r.Wait(ctx, k, Namespace, r.uid); err != nil {
		return err
	}
	if err := EnrollGPU(ctx, k); err != nil {
		return err
	}
	const protected = "os-protected"
	for _, name := range []string{framework, "os-platform", "os-network", "os-gateway", "os-mesh", protected} {
		if err := r.scopeSpace(ctx, k, name, "", name != protected); err != nil {
			return err
		}
	}
	spaces := r.EntryNamespaces()
	for _, name := range spaces {
		if err := r.scopeSpace(ctx, k, name, strings.TrimPrefix(name, "user-space-"), false); err != nil {
			return err
		}
	}
	source := func(ns string, keys ...string) Source {
		owner := ""
		if strings.HasPrefix(ns, "user-space-") {
			owner = strings.TrimPrefix(ns, "user-space-")
		}
		return Source{Namespace: ns, UID: r.sources[ns], Owner: owner, Services: keys}
	}
	dependencies := []Source{source(framework, "integration-files", "integration-backup", "infisical-events"), source(protected, "infisical-integration"), source("os-gateway", "infisical-gateway")}
	// Inventory references can be cyclic. Publish all before readback.
	for _, space := range spaces {
		id := r.tenants[space]
		var target *Bootstrap
		if space == r.userSpace {
			id = r.owner
			target = r.wizard
		}
		if id == "" {
			return fmt.Errorf("missing tenant identity")
		}
		if err := r.record(ctx, k, "entry-"+space, map[string]string{ownerUID: string(id), namespaceUID: string(r.sources[space])}, nil); err != nil {
			return err
		}
		plan := Plan{UID: r.sources[space], Owner: strings.TrimPrefix(space, "user-space-"), State: 2, Wizard: target, Dependencies: []Source{source("os-gateway", "mesh-inbound"), source(framework, "mesh-inbound"), source(space, "mesh-inbound")}}
		if err := r.Transfer(ctx, k, space, plan); err != nil {
			return err
		}
		if err := r.enableEntry(ctx, k, space); err != nil {
			return err
		}
		dependencies = append(dependencies, source(space, "integration-bfl", "infisical-desktop"))
	}
	if err := r.Transfer(ctx, k, protected, Plan{UID: r.sources[protected], State: 2, Dependencies: dependencies}); err != nil {
		return err
	}
	// The controller must publish platform connectivity before Linkerd or
	// any injected workload starts. Peers are enrolled before cyclic edges.
	for _, ns := range []string{"os-mesh", "os-gateway", framework, platform, "os-network"} {
		plan := Plan{UID: r.sources[ns], State: 2}
		for _, peer := range []string{"os-mesh", "os-gateway", framework, platform, "os-network", protected} {
			if paths := platformPaths(ns, peer); len(paths) > 0 {
				plan.Dependencies = append(plan.Dependencies, source(peer, paths...))
			}
		}
		for _, space := range spaces {
			plan.Dependencies = append(plan.Dependencies, source(space, platformPaths(ns, "user-space")...))
		}
		if err := r.Transfer(ctx, k, ns, plan); err != nil {
			return err
		}
	}
	for _, ns := range append(spaces, protected, "os-mesh", "os-gateway", framework, platform, "os-network") {
		if err := r.Wait(ctx, k, ns, r.sources[ns]); err != nil {
			return err
		}
	}
	return nil
}

func gpuNamespace(ns *core.Namespace) bool {
	return ns.Name == "os-gpu" && ns.Labels["app.kubernetes.io/managed-by"] == "Helm" &&
		ns.Annotations["meta.helm.sh/release-name"] == "hami" && ns.Annotations["meta.helm.sh/release-namespace"] == "kube-system"
}

// EnrollGPU handles both installation orders. Never adopt an unrelated namespace
// with the same name, or bootstrap a traffic installation on a GPU-only update.
func EnrollGPU(ctx context.Context, k kubernetes.Interface) error {
	gpu, err := k.CoreV1().Namespaces().Get(ctx, "os-gpu", meta.GetOptions{})
	if err != nil {
		return ignoreMissing(err)
	}
	if !gpuNamespace(gpu) {
		return nil
	}
	ns, err := k.CoreV1().Namespaces().Get(ctx, Namespace, meta.GetOptions{})
	if err != nil {
		return ignoreMissing(err)
	}
	if !ownedIdentity(ns) || ns.Annotations[executorUID] == "" {
		return fmt.Errorf("invalid traffic executor identity")
	}
	r := Rollout{uid: ns.UID, account: types.UID(ns.Annotations[executorUID])}
	if err := r.Transfer(ctx, k, gpu.Name, Plan{UID: gpu.UID, State: 2}); err != nil {
		return err
	}
	return r.Wait(ctx, k, gpu.Name, gpu.UID)
}

func platformPaths(target, source string) []string {
	switch target {
	case "os-mesh":
		if source != "os-network" {
			return []string{"mesh-control"}
		}
	case "os-gateway":
		if source == "os-network" {
			return []string{"entry-l4"}
		}
		if source != "os-mesh" {
			return []string{"mesh-inbound"}
		}
	case framework:
		switch source {
		case "os-gateway":
			return []string{"mesh-inbound", "allow-app-gateway-caller-jwt-jwks"}
		case "user-space":
			return []string{"mesh-inbound", "files-np"}
		case framework, platform, "os-protected":
			return []string{"mesh-inbound"}
		}
	case platform:
		switch source {
		case "os-network":
			return []string{"headscale-postgres", "headscale-nats", "headscale-lldap", "zot-from-l4-gateway"}
		case "user-space":
			return []string{"citus", "kvrocks", "nats"}
		case framework, platform:
			return []string{"mesh-inbound"}
		}
	case "os-network":
		switch source {
		case framework:
			return []string{"headscale-vault", "headscale-management"}
		case "user-space":
			return []string{"headscale-desktop"}
		}
	}
	return nil
}

func (r *Rollout) enableEntry(ctx context.Context, k kubernetes.Interface, space string) error {
	ns, err := k.CoreV1().Namespaces().Get(ctx, space, meta.GetOptions{})
	if err != nil {
		return err
	}
	if ns.UID != r.sources[space] || ns.DeletionTimestamp != nil || ns.Annotations[installation] != string(r.uid) {
		return fmt.Errorf("tenant changed during handoff")
	}
	const enabled = "gateway.olares.io/entry-enabled"
	if ns.Labels[enabled] != "true" {
		ns.Labels[enabled] = "true"
		if _, err = k.CoreV1().Namespaces().Update(ctx, ns, meta.UpdateOptions{}); err != nil {
			return err
		}
	}
	return nil
}
func (r *Rollout) Platform(ctx context.Context, k kubernetes.Interface, root string, fresh bool, values map[string]any) error {
	id, err := PrepareCitus(ctx, k, root, r.uid, fresh)
	if err != nil {
		return err
	}
	values["trafficMiddleware"] = true
	values["citusAdminUID"] = string(id)
	values["traffic"] = map[string]any{"entryNamespaces": r.EntryNamespaces(), "accessMode": defaultAccessMode, "entryMTLS": true, "verifyUsers": true, "installationUID": string(r.uid), "sharedJWKSUID": string(r.key), "receiverImage": r.image, "l4Image": r.l4}
	return nil
}
func (r *Rollout) WaitMiddleware(ctx context.Context, k kubernetes.Interface) error {
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		sts, e := k.AppsV1().StatefulSets(platform).Get(ctx, "citus", meta.GetOptions{})
		if e != nil {
			return false, ignoreMissing(e)
		}
		op, e := k.AppsV1().Deployments(platform).Get(ctx, "tapr-middleware", meta.GetOptions{})
		if e != nil {
			return false, ignoreMissing(e)
		}
		return sts.DeletionTimestamp == nil && sts.Status.ObservedGeneration == sts.Generation && sts.Status.ReadyReplicas > 0 && op.DeletionTimestamp == nil && op.Spec.Template.Spec.ServiceAccountName == "middleware-operator" && op.Status.ObservedGeneration == op.Generation && op.Status.AvailableReplicas > 0, nil
	})
}
func ignoreMissing(err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
