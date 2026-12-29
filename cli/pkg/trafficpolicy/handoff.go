package trafficpolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	scope     = "access.olares.io/network-uid"
	writer    = "olares-network-writer"
	managedBy = "app.kubernetes.io/managed-by"
)

type Source struct {
	Namespace, Owner string
	UID              types.UID
	Services         []string
}

type Bootstrap struct{ Node, Pin string }

type Plan struct {
	UID          types.UID
	Owner        string
	State        int
	Dependencies []Source
	Previous     map[string]string `json:"Previous,omitempty"` // Decode old plans only.
	WebhookHosts []string
	Wizard       *Bootstrap
}

func guarded(ctx context.Context, k kubernetes.Interface) error {
	api := k.AdmissionregistrationV1()
	for _, name := range []string{writer, "olares-network-enrollment", "olares-mesh-writer"} {
		p, err := api.ValidatingAdmissionPolicies().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		b, err := api.ValidatingAdmissionPolicyBindings().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if p.DeletionTimestamp != nil || p.Spec.FailurePolicy == nil || *p.Spec.FailurePolicy != admission.Fail || len(p.Spec.Validations) == 0 ||
			p.Status.ObservedGeneration != p.Generation || p.Status.TypeChecking != nil && len(p.Status.TypeChecking.ExpressionWarnings) > 0 ||
			b.DeletionTimestamp != nil || b.Spec.PolicyName != name || b.Spec.MatchResources != nil || !slices.Contains(b.Spec.ValidationActions, admission.Deny) {
			return fmt.Errorf("network guard %s not ready", name)
		}
	}
	return nil
}

// Transfer verifies the namespace and publishes desired inputs. Only the TPC
// reads and replaces legacy policies, after compiling the complete baseline.
func (r *Rollout) Transfer(ctx context.Context, k kubernetes.Interface, name string, plan Plan) error {
	if r.uid == "" || r.account == "" || plan.UID == "" || plan.State < 1 || plan.State > 3 {
		return errors.New("invalid network handoff")
	}
	if !r.guarded {
		if err := guarded(ctx, k); err != nil {
			return err
		}
	}
	ns, err := k.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if ns.UID != plan.UID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels["bytetrade.io/ns-owner"] != plan.Owner {
		return errors.New("target changed")
	}
	switch name {
	case Namespace:
		if !ownedIdentity(ns) || ns.UID != r.uid || ns.Annotations[executorUID] != string(r.account) || ns.Labels["access.olares.io/managed"] != "true" {
			return errors.New("traffic controller namespace changed")
		}
	case "os-gpu":
		if !gpuNamespace(ns) {
			return errors.New("GPU release changed")
		}
	}
	enrolled := ns.Labels[scope] == string(ns.UID) && ns.Annotations[installation] == string(r.uid)
	if !enrolled && (ns.Labels[scope] != "" || ns.Annotations[installation] != "") {
		return errors.New("foreign enrollment")
	}
	configs := k.CoreV1().ConfigMaps(Namespace)
	key := "network-" + name
	live, err := configs.Get(ctx, key, meta.GetOptions{})
	create := apierrors.IsNotFound(err)
	if create {
		live = &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: key, Namespace: Namespace, Annotations: map[string]string{installation: string(r.uid)}}}
	} else if err != nil {
		return err
	} else {
		var old Plan
		decoder := json.NewDecoder(bytes.NewBufferString(live.Data["inventory"]))
		decoder.DisallowUnknownFields()
		if !ownedPlan(live, r.uid) || decoder.Decode(&old) != nil || old.UID != plan.UID || old.Owner != plan.Owner || old.State != plan.State || !sameSources(old.Dependencies, plan.Dependencies) {
			return errors.New("conflicting network plan")
		}
	}
	body, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	if live.Data["inventory"] != string(body) {
		live.Data = map[string]string{"inventory": string(body)}
		if create {
			_, err = configs.Create(ctx, live, meta.CreateOptions{})
		} else {
			_, err = configs.Update(ctx, live, meta.UpdateOptions{})
		}
		if err != nil {
			return err
		}
	}
	roles := k.RbacV1().RoleBindings(name)
	binding := &rbac.RoleBinding{ObjectMeta: meta.ObjectMeta{Name: writer, Namespace: name, Annotations: map[string]string{installation: string(r.uid)}},
		RoleRef:  rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: writer},
		Subjects: []rbac.Subject{{Kind: "ServiceAccount", Namespace: Namespace, Name: Name}}}
	old, err := roles.Get(ctx, writer, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = roles.Create(ctx, binding, meta.CreateOptions{})
	} else if err == nil && (old.DeletionTimestamp != nil || old.Annotations[installation] != string(r.uid) || binding.RoleRef != old.RoleRef || !reflect.DeepEqual(binding.Subjects, old.Subjects)) {
		return errors.New("foreign writer binding")
	}
	if err != nil || enrolled {
		return err
	}
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	if ns.Annotations == nil {
		ns.Annotations = map[string]string{}
	}
	ns.Labels[scope] = string(ns.UID)
	ns.Annotations[installation] = string(r.uid)
	_, err = k.CoreV1().Namespaces().Update(ctx, ns, meta.UpdateOptions{})
	return err
}

func sameSources(old, next []Source) bool {
	byName := make(map[string]Source, len(old))
	for _, s := range old {
		byName[s.Namespace] = s
	}
	for _, s := range next {
		if prior, ok := byName[s.Namespace]; ok && (prior.UID != s.UID || prior.Owner != s.Owner) {
			return false
		}
	}
	return true
}

func ownedPlan(cm *core.ConfigMap, uid types.UID) bool {
	return uid != "" && cm.DeletionTimestamp == nil && cm.Annotations[installation] == string(uid) &&
		cm.Annotations["meta.helm.sh/release-name"] == "" && len(cm.OwnerReferences) == 0 &&
		len(cm.BinaryData) == 0 && len(cm.Data) == 1 && json.Valid([]byte(cm.Data["inventory"]))
}

func (r *Rollout) owned(p *net.NetworkPolicy, uid types.UID) bool {
	return p.DeletionTimestamp == nil && p.Labels[scope] == string(uid) && p.Labels[managedBy] == Name && p.Annotations[installation] == string(r.uid)
}

func (r *Rollout) Wait(ctx context.Context, k kubernetes.Interface, name string, uid types.UID) error {
	count, baseline, current := 0, false, false
	err := wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		ns, err := k.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		// New app-service enrollments may still be waiting for the tenant
		// receipt. Never wait through a namespace replacement or a foreign pin.
		if r.workloads[name] == uid && uid != "" && ns.UID == uid && ns.DeletionTimestamp == nil && ns.Labels[scope] == "" && ns.Annotations[installation] == "" {
			return false, nil
		}
		if ns.UID != uid || ns.DeletionTimestamp != nil || ns.Labels[scope] != string(uid) || ns.Annotations[installation] != string(r.uid) {
			return false, errors.New("enrollment replaced")
		}
		list, err := k.NetworkingV1().NetworkPolicies(name).List(ctx, meta.ListOptions{})
		if err != nil {
			return false, err
		}
		cm, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, "network-"+name, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		if cm.DeletionTimestamp != nil || cm.Annotations[installation] != string(r.uid) || cm.UID == "" || cm.ResourceVersion == "" {
			return false, errors.New("network inventory replaced")
		}
		count, baseline = len(list.Items), false
		current = count > 0 && list.Continue == "" && (list.RemainingItemCount == nil || *list.RemainingItemCount == 0)
		revision := string(cm.UID) + "/" + cm.ResourceVersion
		expected := strconv.Itoa(count)
		for i := range list.Items {
			p := &list.Items[i]
			if !r.owned(p, uid) || p.Annotations["access.olares.io/network-revision"] != revision ||
				p.Annotations["access.olares.io/network-count"] != expected {
				current = false
				continue
			}
			if p.Name == "others-np" && len(p.Spec.Ingress) == 0 && slices.Equal(p.Spec.PolicyTypes, []net.PolicyType{net.PolicyTypeIngress}) && len(p.Spec.PodSelector.MatchLabels)+len(p.Spec.PodSelector.MatchExpressions) == 0 {
				baseline = true
			}
		}
		return baseline && current, nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	// Read the controller only on timeout. Never include object contents or
	// secondary API errors in the diagnostic.
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ready := "unknown"
	if d, e := k.AppsV1().Deployments(Namespace).Get(probe, Name, meta.GetOptions{}); e == nil {
		ready = strconv.FormatBool(d.DeletionTimestamp == nil && d.Status.ObservedGeneration == d.Generation && d.Status.ReadyReplicas > 0)
	}
	return fmt.Errorf("network baseline timeout: namespace=%q policies=%d defaultDeny=%t inventoryCurrent=%t controllerReady=%s: %w",
		name, count, baseline, current, ready, err)
}
