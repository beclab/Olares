package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	reg "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	strict "sigs.k8s.io/json"
)

const (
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

// Authority is rebuilt from the guarded scope and native workload identities.
type Authority struct {
	Fences       map[string]Fence
	EntryHosts   []string
	Writers      WriterGuard
	approvalMode string
}

func (r Registry) Platform(ctx context.Context, uid types.UID) (Authority, string, error) {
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
	if ns.Labels[ManagedKey] == "true" {
		a.approvalMode = ns.Annotations[ApprovalModeKey]
		if a.approvalMode == "" {
			a.approvalMode = "automatic"
		}
	}
	if hosts := ns.Annotations[Group+"/entry-hosts"]; hosts != "" {
		a.EntryHosts = strings.Split(hosts, ",")
	}
	if routes := ns.Annotations[Group+"/entry-routes"]; routes != "" {
		var entries map[string]EntryRoutes
		if issues, e := strict.UnmarshalStrict([]byte(routes), &entries); e != nil || len(issues) > 0 {
			return a, "", fmt.Errorf("invalid Entry routes")
		}
		for name, ids := range entries {
			f := fences[name]
			if !f.Mesh || len(ids) == 0 {
				return a, "", fmt.Errorf("unmanaged Entry namespace")
			}
			f.EntryRoutes = ids
			f.EntryWriterUID = types.UID(ns.Annotations[Group+"/entry-writer"])
			fences[name] = f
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
	if len(a.EntryHosts) > 0 || hasEntry(a.Fences) {
		data, _ := json.Marshal([]any{a.EntryHosts, a.Fences})
		pins[Group+"/entry-digest"] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	for name, id := range a.Writers {
		pins[Group+"/"+name] = string(id)
	}
	return pins
}

func CheckGuard(g *reg.ValidatingWebhookConfiguration, pins map[string]string) error {
	if g == nil || g.Name != GuardName || g.DeletionTimestamp != nil || len(g.Webhooks) == 0 {
		return fmt.Errorf("unavailable access guard")
	}
	for key, v := range pins {
		if v == "" || g.Annotations[key] != v {
			return fmt.Errorf("unbound access guard: %s", key)
		}
	}
	return nil
}

func hasEntry(fences map[string]Fence) bool {
	for _, f := range fences {
		if len(f.EntryRoutes) > 0 {
			return true
		}
	}
	return false
}
