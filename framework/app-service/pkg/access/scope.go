package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	strict "sigs.k8s.io/json"
)

const (
	ApprovalModeKey = Group + "/approval-mode"
	GuardName       = "access-guard"
	InstallationKey = Group + "/installation"
	ScopeKey        = Group + "/scope"
	NamespacesKey   = Group + "/namespaces"
)

// Only the platform may opt namespaces into an exclusive handoff. The
// admission registration pins the canonical scope and the writer identities.
func Scope(ns *core.Namespace, uid types.UID) (map[string]Fence, string, error) {
	if uid == "" || ns.Name != Namespace || ns.UID != uid || ns.DeletionTimestamp != nil {
		return nil, "", fmt.Errorf("unavailable access namespace")
	}
	raw := ns.Annotations[NamespacesKey]
	values := map[string]string{}
	if raw != "" {
		if issues, err := strict.UnmarshalStrict([]byte(raw), &values); err != nil || len(issues) > 0 || values == nil {
			return nil, "", fmt.Errorf("invalid handoff")
		}
	}
	result := map[string]Fence{}
	for name, v := range values {
		id, mesh, _ := strings.Cut(v, "/")
		if id == "" || name == Namespace || len(validation.IsDNS1123Label(name)) > 0 || mesh != "true" && mesh != "false" {
			return nil, "", fmt.Errorf("invalid handoff")
		}
		result[name] = Fence{UID: types.UID(id), Mesh: mesh == "true", Ready: true}
	}
	data, err := json.Marshal(values)
	return result, fmt.Sprintf("%x", sha256.Sum256(data)), err
}

// WithdrawOnly allows a verified executor to detach stale policies during
// admission repair. It cannot publish a new binding or issue a grant.
func (a Authority) WithdrawOnly() bool { return a.withdrawOnly }

// Authority is rebuilt from the guarded scope and native workload identities.
type Authority struct {
	installation types.UID
	Fences       map[string]Fence
	EntryHosts   []string
	Writers      WriterGuard
	withdrawOnly bool
	approvalMode string
	inventory    builtinInventory
}

func (r Registry) Platform(ctx context.Context, uid types.UID) (Authority, string, error) {
	return r.platform(ctx, uid, true)
}

func (r Registry) platform(ctx context.Context, uid types.UID, includeEntry bool) (Authority, string, error) {
	var a Authority
	k := r.Client.CoreV1()
	ns, err := k.Namespaces().Get(ctx, Namespace, metav1.GetOptions{})
	if err != nil {
		return a, "", err
	}
	fences, digest, err := Scope(ns, uid)
	if err != nil {
		return a, "", err
	}
	a.Fences = fences
	a.installation = uid
	if ns.Labels[ManagedKey] == "true" {
		var configured bool
		a.approvalMode, configured = ns.Annotations[ApprovalModeKey]
		if !configured {
			a.approvalMode = "automatic"
		}
	}
	if includeEntry {
		if err := a.loadEntry(ns); err != nil {
			return Authority{}, "", err
		}
	}
	a.Writers = WriterGuard{}
	for _, role := range WriterRoles() {
		sa, err := k.ServiceAccounts(Namespace).Get(ctx, role.Name, metav1.GetOptions{})
		if err != nil || sa.UID == "" || sa.DeletionTimestamp != nil {
			return a, "", fmt.Errorf("unbound access writer %s", role.Name)
		}
		a.Writers[role.Name] = sa.UID
	}
	return a, digest, nil
}

func (a Authority) Pins(uid types.UID, digest string) map[string]string {
	pins := map[string]string{InstallationKey: string(uid), ScopeKey: digest}
	for name, id := range a.Writers {
		pins[Group+"/"+name] = string(id)
	}
	return pins
}

// Entry metadata is written exclusively by app-admission. It is not
// installation identity and must not be a prerequisite for Pod credentials.
func (a *Authority) loadEntry(ns *core.Namespace) error {
	if hosts := ns.Annotations[Group+"/entry-hosts"]; hosts != "" {
		a.EntryHosts = strings.Split(hosts, ",")
	}
	if routes := ns.Annotations[Group+"/entry-routes"]; routes != "" {
		var entries map[string]EntryRoutes
		if issues, e := strict.UnmarshalStrict([]byte(routes), &entries); e != nil || len(issues) > 0 || entries == nil {
			return fmt.Errorf("invalid Entry routes")
		}
		for name, ids := range entries {
			f := a.Fences[name]
			if !f.Mesh || len(ids) == 0 {
				return fmt.Errorf("unmanaged Entry namespace")
			}
			for registry, uid := range ids {
				if registry == "" || uid == "" {
					return fmt.Errorf("incomplete Entry registry identity")
				}
			}
			f.EntryRoutes = ids
			f.EntryWriterUID = types.UID(ns.Annotations[Group+"/entry-writer"])
			a.Fences[name] = f
		}
	}
	return nil
}
