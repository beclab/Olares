package webhook

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	iam "github.com/beclab/api/iam/v1alpha2"
	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Legacy grants predate the declarative port contract.
func expectedPort(r access.Receiver) bool {
	switch r.Service + "/" + r.PortName {
	case "files-service/internal":
		return r.Namespace == "os-framework" && r.Account == "files-server" && r.Port == 8081 && r.TargetPort == 8081
	case "app-service/api":
		return r.Port == 6755 && r.TargetPort == 6755
	case "infisical-service/sidecar":
		return r.Namespace == "os-protected" && r.Account == "infisical-sa" && r.Port == 8080 && r.TargetPort == 8080
	case "vault-server/admin":
		return r.Namespace == "os-framework" && r.Account == "bfl-vault" && r.Port == 3010 && r.TargetPort == 3010
	case "vault-server/server":
		return r.Port == 3000 && r.TargetPort == 3000
	case "authelia-backend/authelia":
		return r.Port == 9091 && r.TargetPort == 9091
	case "appstore-service/appstore-backend":
		return r.Port == 81 && r.TargetPort == 8080
	case "appstore-service/chart-repo":
		return r.Port == 82 && r.TargetPort == 82
	}
	return false
}

// Check only an explicitly requested handoff. The installer never receives the
// catalog or identities. A nonce ties the answer to one upgrade attempt.
func checkHandoff(ctx context.Context, c client.Client, r access.Registry, uid types.UID, revision string) error {
	const requestKey = access.Group + "/handoff-request"
	const resultKey = access.Group + "/handoff-ready"
	var cm core.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: "traffic-policy-status"}, &cm); err != nil {
		return err
	}
	raw := cm.Annotations[requestKey]
	if raw == "" || cm.Annotations["revision"] != revision || cm.Annotations[access.Group+"/network-installation"] != string(uid) || cm.DeletionTimestamp != nil {
		return nil
	}
	// One serialized install/upgrade pipeline owns the revision.
	parts := strings.Split(raw, "/")
	if len(parts) != 6 || parts[0] != revision || parts[1] == "" {
		return nil
	}
	expires, err := time.Parse(time.RFC3339, parts[2])
	if err != nil || !time.Now().Before(expires) || time.Until(expires) > 6*time.Minute {
		return nil
	}
	var guard admission.ValidatingWebhookConfiguration
	if err = c.Get(ctx, client.ObjectKey{Name: access.GuardName}, &guard); err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	if strings.HasPrefix(guard.Annotations[resultKey], digest+"/") {
		return nil
	}
	a, err := r.Guarded(ctx, uid)
	if err != nil {
		return err
	}
	switch parts[3] {
	case "middleware":
		if parts[4] != "" || parts[5] != "" {
			return fmt.Errorf("unexpected tenant on middleware request")
		}
		ready, err := MiddlewareReady(ctx, c)
		if err != nil || !ready {
			return err
		}
	case "install", "upgrade":
		if cm.Annotations[access.Group+"/helm-complete"] != revision {
			return nil
		}
		if err = tenantHandoff(ctx, c, r, a, revision, parts[4], types.UID(parts[5]), parts[3] == "upgrade"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown traffic handoff")
	}
	// Use resourceVersion to reject a concurrent scope, guard or grant change.
	if !time.Now().Before(expires) {
		return nil
	}
	guard.Annotations[resultKey] = digest + "/" + time.Now().UTC().Format(time.RFC3339)
	return c.Update(ctx, &guard)
}

func tenantHandoff(ctx context.Context, c client.Reader, r access.Registry, a access.Authority, revision, user string, id types.UID, upgrade bool) error {
	if len(validation.IsDNS1123Label("user-system-"+user)) != 0 || len(validation.IsDNS1123Label(user)) != 0 || id == "" {
		return fmt.Errorf("invalid handoff tenant")
	}
	var u iam.User
	if err := c.Get(ctx, client.ObjectKey{Name: user}, &u); err != nil {
		return err
	}
	if u.UID != id || u.DeletionTimestamp != nil {
		return fmt.Errorf("handoff tenant changed")
	}
	space := "user-space-" + user
	for _, name := range []string{space, "user-system-" + user, "os-framework", "os-gateway", "os-protected"} {
		var ns core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
			return err
		}
		if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || name != "user-system-"+user && a.Fences[name].UID != ns.UID {
			return fmt.Errorf("unverified handoff scope %s", name)
		}
		if strings.HasPrefix(name, "user-") {
			kind := security.UserSpace
			if name != space {
				kind = security.Internal
			}
			if ns.Labels[security.TenantUID] != string(id) || ns.Labels[security.NamespaceOwnerLabel] != user || ns.Labels[security.NamespaceTypeLabel] != kind {
				return fmt.Errorf("tenant ownership conflict in %s", name)
			}
		}
	}
	completed := upgrade && u.Annotations["bytetrade.io/wizard-status"] == "completed"
	phase := "install"
	if upgrade {
		phase = "upgrade"
	}
	extra, err := a.RequiredReceivers(phase)
	if err != nil {
		return err
	}
	if pending, err := checkBuiltins(ctx, c, user, completed, extra...); err != nil {
		return err
	} else if pending != "" {
		return fmt.Errorf("waiting for %s", pending)
	}
	grants, err := a.BuiltinPolicies(ctx, r, revision)
	if err != nil {
		return err
	}
	// Applied status is short-lived. Recheck the pinned receiver and each
	// distinct caller against current workload and service account UIDs.
	for name, set := range grants.Sets {
		pin, err := access.PublishedReceiver(set)
		if err != nil {
			return err
		}
		live, err := r.Receiver(ctx, set, a.Fences[pin.Namespace].UID)
		target, parseErr := access.Target(set)
		if err != nil || parseErr != nil || target.Workload == nil && !expectedPort(live) || !reflect.DeepEqual(live, pin) {
			return fmt.Errorf("handoff receiver changed for %s", name)
		}
	}
	digests := map[[6]string]string{}
	for name, p := range grants.Policies {
		ref, _, _ := unstructured.NestedString(p.Object, "spec", "system", "targetRef")
		source, err := access.SystemSource(p)
		if err != nil {
			return err
		}
		caller := space
		if source.NamespaceType == "Platform" {
			caller = source.Namespace
		}
		wizard := completed && source.Application == "wizard" && source.Account == "bfl-wizard"
		key := source.Key(caller)
		if !wizard && digests[key] == "" {
			w, err := r.ResolveSource(ctx, caller, a.Fences[caller].UID, source)
			if err != nil || w.Instance.AccountUID == "" || w.Instance.WorkloadUID == "" {
				return fmt.Errorf("unavailable handoff caller for %s", name)
			}
			digests[key] = w.Instance.Digest()
		}
		release := access.SystemRelease{Set: grants.Sets[ref], Policy: p}
		ids, current := release.ObservedBindings(time.Now())
		if !current || !wizard && (ids[caller] == "" || ids[caller] != digests[key]) {
			return fmt.Errorf("waiting for current tenant grant %s", name)
		}
	}
	return nil
}
