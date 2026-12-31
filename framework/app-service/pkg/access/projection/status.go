package projection

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

// Bound ordinary status publication only. Invalidation must cover every stale pin.
const maxStatusUpdates = 64

var policies = schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appaccesspolicies"}

// Native sidecars and receiver endpoints have already been checked by binding.
// A route shared by multiple grants needs only one Linkerd status check.
func (out Output) readiness(live, want meshObjects) map[types.UID]bool {
	dependencies := map[string][]string{}
	for key, obj := range want {
		if obj.GetKind() != "AuthorizationPolicy" {
			continue
		}
		route := value(obj, "spec", "targetRef", "name")
		dependencies[route] = append(dependencies[route], key)
		for _, kind := range []string{"MeshTLSAuthentication/", "NetworkAuthentication/"} {
			if auth := kind + obj.GetName(); want[auth] != nil {
				dependencies[route] = append(dependencies[route], auth)
			}
		}
	}
	accepted := map[string]bool{}
	ready := map[types.UID]bool{}
	for id, routes := range out.routes {
		ready[id] = len(routes) > 0
		for _, name := range routes {
			ok, seen := accepted[name]
			if !seen {
				parent := access.AcceptedServer(live["HTTPRoute/"+name])
				server := "Server/" + parent
				ok = parent != "" && sameMesh(live[server], want[server])
				ok = ok && sameMesh(live["HTTPRoute/"+name], want["HTTPRoute/"+name])
				for _, key := range dependencies[name] {
					ok = ok && sameMesh(live[key], want[key])
				}
				ok = ok && len(dependencies[name]) > 0
				accepted[name] = ok
			}
			if !ok {
				ready[id] = false
				break
			}
		}
	}
	return ready
}

func setReady(status object, generation int64, ready bool) {
	state, reason := "False", "AwaitingProjection"
	if ready {
		state, reason = "True", "RoutesAccepted"
	}
	conditions, _ := status["conditions"].([]any)
	next := object{
		"type": "DataPlaneReady", "status": state, "reason": reason, "message": "",
		"observedGeneration": generation, "lastTransitionTime": time.Now().UTC().Format(time.RFC3339),
	}
	for n, item := range conditions {
		current, _ := item.(object)
		if current["type"] == "DataPlaneReady" {
			if current["status"] == state && current["lastTransitionTime"] != nil {
				next["lastTransitionTime"] = current["lastTransitionTime"]
			}
			conditions[n] = next
			return
		}
	}
	status["conditions"] = append(conditions, next)
}

// Withdraw cutover evidence before changing the mesh. Keep the existing
// identity pins until removal has been read back. An unavailable status API
// must never prevent the controller from revoking a grant.
func (i Installation) invalidate(ctx context.Context, r access.Registry, out Output) error {
	var errs []error
	for _, pin := range i.Pins {
		if pin.GetKind() != "AppAccessPolicy" || value(pin, "status", "observedProjection") == "" {
			continue
		}
		id := pin.GetUID()
		if i.ready[id] {
			ids, _, _ := unstructured.NestedStringMap(pin.Object, "status", "identities")
			if maps.Equal(ids, out.matched[id]) {
				continue
			}
		}
		p := pin.DeepCopy()
		status, _ := p.Object["status"].(object)
		delete(status, "observedProjection")
		setReady(status, p.GetGeneration(), false)
		if _, err := r.Dynamic.Resource(policies).Namespace(access.Namespace).UpdateStatus(ctx, p, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// report requires readback of every output for each reported policy.
// Applied does not imply proxy readiness or data-plane verification.
func (i Installation) report(ctx context.Context, r access.Registry, matched map[types.UID]map[string]string) (bool, error) {
	updated := 0
	for _, g := range i.Registrations {
		pin := g.Policy
		if !access.Current(pin, "AppAccessPolicy") {
			return false, fmt.Errorf("missing enrolled policy")
		}
		p, err := r.Read(ctx, "appaccesspolicies", pin.GetName())
		if err != nil {
			return false, err
		}
		if !access.Current(p, "AppAccessPolicy") || p.GetUID() != pin.GetUID() {
			if len(matched[pin.GetUID()]) != 0 {
				return false, nil
			}
			continue
		}
		identities := matched[pin.GetUID()]
		count := int64(len(identities))
		state, _, _ := unstructured.NestedString(p.Object, "spec", "desiredState")
		phase, reason := "Blocked", "NoVerifiedBinding"
		if state != "Revoked" && p.GetGeneration() != pin.GetGeneration() {
			return false, nil
		}
		if state == "Revoked" {
			if count != 0 {
				return false, nil
			}
			phase, reason = "Revoked", "AuthorizationRemoved"
		} else if count > 0 {
			if state != "Active" || !reflect.DeepEqual(p.Object["spec"], pin.Object["spec"]) {
				return false, fmt.Errorf("policy changed during reconciliation")
			}
			phase, reason = "Applied", "ResourcesConverged"
		}
		status := object{"phase": phase, "reason": reason, "matchedInstances": count, "observedGeneration": p.GetGeneration()}
		if g.Set != nil && g.Set.GetGeneration() > 0 {
			status["observedTargetGeneration"] = g.Set.GetGeneration()
		}
		if count > 0 {
			if i.projection != "" && i.ready[pin.GetUID()] {
				status["observedProjection"] = i.projection
			}
			raw := object{}
			for name, digest := range identities {
				raw[name] = digest
			}
			status["identities"] = raw
		}
		if publication, ok, _ := unstructured.NestedMap(p.Object, "status", "publication"); ok {
			status["publication"] = publication
		}
		if conditions, ok, _ := unstructured.NestedSlice(p.Object, "status", "conditions"); ok {
			status["conditions"] = conditions
		}
		setReady(status, p.GetGeneration(), count > 0 && i.ready[pin.GetUID()])
		if reflect.DeepEqual(p.Object["status"], status) {
			continue
		}
		p.Object["status"] = status
		_, err = r.Dynamic.Resource(policies).Namespace(access.Namespace).UpdateStatus(ctx, p, metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict})
		updated++
		if err != nil || updated >= maxStatusUpdates {
			return false, err
		}
	}
	return updated == 0, nil
}
