package trafficpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
	Previous     map[string]string
	WebhookHosts []string
	Wizard       *Bootstrap
}

func guarded(ctx context.Context, k kubernetes.Interface) error {
	api := k.AdmissionregistrationV1()
	for _, name := range []string{writer, "olares-network-enrollment"} {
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

// Transfer accepts only the exact, reviewed legacy object generations. Never
// discover the approved set from the very inventory being taken over.
func (r *Rollout) Transfer(ctx context.Context, k kubernetes.Interface, name string, plan Plan) error {
	if r.uid == "" || r.account == "" || plan.UID == "" || name == Namespace || plan.State < 1 || plan.State > 3 {
		return errors.New("invalid network handoff")
	}
	if err := guarded(ctx, k); err != nil {
		return err
	}
	ns, err := k.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if ns.Annotations[peerKey] == "peer" || ns.UID != plan.UID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels["bytetrade.io/ns-owner"] != plan.Owner {
		return errors.New("target changed")
	}
	enrolled := ns.Labels[scope] == string(ns.UID) && ns.Annotations[installation] == string(r.uid)
	if !enrolled && (ns.Labels[scope] != "" || ns.Annotations[installation] != "") {
		return errors.New("foreign enrollment")
	}
	existing, err := k.NetworkingV1().NetworkPolicies(name).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	if existing.Continue != "" {
		return errors.New("incomplete policy list")
	}
	for _, p := range existing.Items {
		if enrolled && r.owned(&p, plan.UID) {
			continue
		}
		if plan.State == 1 || p.UID == "" || p.ResourceVersion == "" || plan.Previous[p.Name] != string(p.UID)+"/"+p.ResourceVersion ||
			len(p.Finalizers)+len(p.OwnerReferences)+len(p.Spec.Egress) > 0 || !slices.Equal(p.Spec.PolicyTypes, []net.PolicyType{net.PolicyTypeIngress}) {
			return fmt.Errorf("unreviewed policy %s/%s", name, p.Name)
		}
	}
	body, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	configs := k.CoreV1().ConfigMaps(Namespace)
	cm := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: "network-" + name, Namespace: Namespace, Annotations: map[string]string{installation: string(r.uid)}}, Data: map[string]string{"inventory": string(body)}}
	live, err := configs.Get(ctx, cm.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = configs.Create(ctx, cm, meta.CreateOptions{})
	} else if err == nil && (live.DeletionTimestamp != nil || live.Annotations[installation] != string(r.uid) || !maps.Equal(cm.Data, live.Data)) {
		return errors.New("conflicting network plan")
	}
	if err != nil {
		return err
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
