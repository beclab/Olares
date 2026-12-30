package mesh

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func ReleaseNamespace(name string) bool {
	return name != "" && name != "default" && !strings.HasPrefix(name, "os-") && !strings.HasPrefix(name, "user-") && !strings.HasPrefix(name, "kube-") && !strings.HasPrefix(name, "kubesphere-") && name != "kubekey-system"
}

const SharedInstallationAnnotation = "access.olares.io/installation"

// AppEnv can create the namespace before Helm and the ApplicationManager.
// Both paths must establish the same identity on the initial create.
func NewReleaseNamespace(name, app, owner, sharedInstallation string) *core.Namespace {
	ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name, Labels: map[string]string{
		"name": name, constants.ApplicationNameLabel: app, constants.ApplicationInstallUserLabel: owner,
	}}}
	if sharedInstallation != "" {
		ns.Labels[constants.AppSharedLabel] = constants.AppSharedTrue
		ns.Labels[security.NamespaceOwnerLabel] = owner
		ns.Labels[security.NamespaceSharedLabel] = "true"
		ns.Annotations = map[string]string{SharedInstallationAnnotation: sharedInstallation}
		SecureSharedNamespace(ns)
	}
	return ns
}

// Helm stores release history in Secrets. Bind that access locally, never
// through the app-service ClusterRole, and never replace a foreign binding.
func BindRelease(ctx context.Context, c client.Client, ns *core.Namespace, app, owner string) error {
	tenant := ns.Name == "user-space-"+owner && ns.Labels["bytetrade.io/ns-owner"] == owner && ns.Annotations["access.olares.io/owner-uid"] != "" && ns.Annotations["access.olares.io/runtime-tenant"] != ""
	application := ReleaseNamespace(ns.Name) && app != "" && ns.Labels[constants.ApplicationNameLabel] == app && ns.Labels[constants.ApplicationInstallUserLabel] == owner
	if owner == "" || ns.UID == "" || ns.DeletionTimestamp != nil || !application && !tenant || ns.Labels["bytetrade.io/ns-owner"] != "" && ns.Labels["bytetrade.io/ns-owner"] != owner {
		return errors.New("unverified release namespace")
	}
	if err := bindInstaller(ctx, c, ns, "olares-application-releases"); err != nil || !application {
		return err
	}
	role := chartRole(ns, app, owner)
	if role == "" {
		return nil
	}
	return bindInstaller(ctx, c, ns, role)
}

// chartRole selects only the permissions delegated by existing charts.
// Unknown releases and user-space namespaces retain history access only.
func chartRole(ns *core.Namespace, app, owner string) string {
	shared := ns.Labels[constants.AppSharedLabel] == constants.AppSharedTrue
	if shared {
		// Upgraded Shared namespaces have a network enrollment pinned to
		// their generation, but no entry annotation. Never replace a stale pin.
		pin, hasEntry := ns.Annotations[SharedInstallationAnnotation]
		if !hasEntry && ns.Labels["access.olares.io/network-uid"] == string(ns.UID) {
			pin = ns.Annotations["access.olares.io/network-installation"]
		}
		if ns.Name != app+"-shared" || pin == "" ||
			ns.Labels[security.NamespaceOwnerLabel] != owner || ns.Labels[security.NamespaceSharedLabel] != "true" {
			return ""
		}
		switch app {
		case "router":
			return "olares-chart-router"
		case "openbot", "speachesv3", "unbound", "whisperservicev3", "whisperwebuiv3":
			return "olares-chart-terminal"
		}
		return ""
	}
	switch app {
	case "mariadb", "minio", "mongodb", "mysql", "rabbitmq":
		if ns.Name == app+"-middleware" {
			return "olares-chart-middleware"
		}
	case "jupyterhub":
		if ns.Name == app+"-"+owner {
			return "olares-chart-jupyterhub"
		}
	case "agentj", "claudecode", "clawdbot", "codex", "context7", "goose", "hermesagent",
		"isaaclab", "mempalace", "minecraft", "nemoclaw", "opencode", "palworld",
		"paperclip", "pool", "tradingagents", "valheim":
		if ns.Name == app+"-"+owner {
			return "olares-chart-terminal"
		}
	}
	return ""
}

// BindTenantInputs grants no Helm history or Secret enumeration in user-system.
func BindTenantInputs(ctx context.Context, c client.Client, ns *core.Namespace, owner, uid string) error {
	if owner == "" || uid == "" || ns.Name != "user-system-"+owner || ns.UID == "" || ns.DeletionTimestamp != nil ||
		ns.Labels["bytetrade.io/ns-owner"] != owner || ns.Labels["bytetrade.io/ns-type"] != "user-internal" || ns.Annotations["access.olares.io/owner-uid"] != uid {
		return errors.New("unverified tenant input namespace")
	}
	return bindInstaller(ctx, c, ns, "olares-tenant-inputs")
}

// BindTenantCleanup is only for enrolled namespaces predating the owner UID.
// Never give an upgraded tenant the runtime installer's read or write access.
func BindTenantCleanup(ctx context.Context, c client.Client, ns *core.Namespace, owner, installation string) error {
	if _, pinned := ns.Annotations["access.olares.io/owner-uid"]; pinned || installation == "" || owner == "" ||
		ns.Name != "user-system-"+owner || ns.UID == "" || ns.DeletionTimestamp != nil || ns.Labels["bytetrade.io/ns-owner"] != owner ||
		ns.Labels["bytetrade.io/ns-type"] != "user-internal" || ns.Annotations["access.olares.io/network-installation"] != installation ||
		ns.Labels["access.olares.io/network-uid"] != string(ns.UID) {
		return errors.New("unverified tenant cleanup namespace")
	}
	return bindInstaller(ctx, c, ns, "olares-tenant-cleanup")
}

func bindInstaller(ctx context.Context, c client.Client, ns *core.Namespace, role string) error {
	want := rbac.RoleBinding{ObjectMeta: meta.ObjectMeta{Name: role, Namespace: ns.Name, Annotations: map[string]string{"access.olares.io/namespace-uid": string(ns.UID)}},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: role},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: "os-framework", Name: "app-service"}}}
	var live rbac.RoleBinding
	err := c.Get(ctx, client.ObjectKeyFromObject(&want), &live)
	if apierrors.IsNotFound(err) {
		// The installer and namespace reconciler can create the same binding.
		// Verify the winner against this namespace UID and the exact subjects.
		if err = c.Create(ctx, &want); !apierrors.IsAlreadyExists(err) {
			return err
		}
		err = c.Get(ctx, client.ObjectKeyFromObject(&want), &live)
	}
	if err != nil {
		return err
	}
	if live.DeletionTimestamp != nil || live.Annotations["access.olares.io/namespace-uid"] != string(ns.UID) || live.RoleRef != want.RoleRef || !slices.Equal(live.Subjects, want.Subjects) {
		return errors.New("conflicting release binding")
	}
	return nil
}
