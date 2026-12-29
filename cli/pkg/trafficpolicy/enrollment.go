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
	trustedTenant := owner != "" && r.tenants[name] != "" && name != r.userSpace
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || (!fromSettings && !trustedTenant) || ns.Labels["bytetrade.io/ns-owner"] != owner || owner != "" && (ns.Name != "user-space-"+owner || !trustedTenant && ns.Annotations["kubesphere.io/creator"] != owner || ns.Labels["bytetrade.io/ns-type"] != "user-space") {
		return fmt.Errorf("unexpected settings namespace %s", name)
	}
	role := ""
	if peer {
		role = "peer"
	}
	if ns.Annotations[installation] != "" || ns.Labels[scope] != "" || ns.Annotations[peerKey] != "" {
		if ns.Annotations[installation] != string(r.uid) || ns.Labels[scope] != string(ns.UID) || ns.Annotations[peerKey] != role {
			return fmt.Errorf("namespace identity changed: %s", name)
		}
	}
	r.sources[name] = ns.UID
	return nil
}

// Pin the same release identities for Helm and the later RBAC handoff.
// No permissions are granted until the admission guards are active.
func (r *Rollout) Scope(ctx context.Context, k kubernetes.Interface) error {
	r.sources = map[string]types.UID{}
	for _, name := range []string{framework, platform, "os-network", "os-gateway", "os-mesh", "os-protected"} {
		if err := r.scopeSpace(ctx, k, name, "", name != "os-protected"); err != nil {
			return err
		}
	}
	for _, name := range r.EntryNamespaces() {
		if err := r.scopeSpace(ctx, k, name, strings.TrimPrefix(name, "user-space-"), false); err != nil {
			return err
		}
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
	if r.userSpace != "user-space-"+user || r.sources[r.userSpace] == "" {
		return fmt.Errorf("owner changed during handoff")
	}
	if err := r.grantWriter(ctx, k, Namespace, r.uid, ""); err != nil {
		return err
	}
	if err := EnrollGPU(ctx, k); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(r.sources)) {
		uid := r.sources[name]
		owner := ""
		if u, ok := strings.CutPrefix(name, "user-space-"); ok {
			owner = u
			id := r.tenants[name]
			if name == r.userSpace {
				id = r.owner
			}
			if id == "" {
				return fmt.Errorf("missing tenant identity")
			}
			if err := r.record(ctx, k, "entry-"+name, map[string]string{ownerUID: string(id), namespaceUID: string(uid)}, nil); err != nil {
				return err
			}
		}
		if err := r.role(ctx, k, name, "olares-mesh-observer"); err != nil {
			return err
		}
		if name == framework || name == "os-protected" {
			if err := r.role(ctx, k, name, "olares-mesh-writer"); err != nil {
				return err
			}
		}
		if err := r.grantWriter(ctx, k, name, uid, owner); err != nil {
			return err
		}
		if owner != "" {
			if err := r.enableEntry(ctx, k, name); err != nil {
				return err
			}
		}
	}
	return r.waitController(ctx, k)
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
	if err := r.grantWriter(ctx, k, gpu.Name, gpu.UID, ""); err != nil {
		return err
	}
	return r.Wait(ctx, k, gpu.Name, gpu.UID)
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
