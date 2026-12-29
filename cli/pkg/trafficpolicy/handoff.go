package trafficpolicy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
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

type Bootstrap struct{ Node, Pin string }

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

// grantWriter binds the executor to a verified namespace. Only the controller
// can compute or replace policies there.
func (r *Rollout) grantWriter(ctx context.Context, k kubernetes.Interface, name string, uid types.UID, owner string) error {
	if r.uid == "" || r.account == "" || uid == "" {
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
	if ns.UID != uid || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive || ns.Labels["bytetrade.io/ns-owner"] != owner {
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
	if err := r.role(ctx, k, name, writer); err != nil || enrolled {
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
	if owner == "" && name != Namespace && name != "os-gpu" && name != "os-protected" {
		ns.Annotations[peerKey] = "peer"
	}
	_, err = k.CoreV1().Namespaces().Update(ctx, ns, meta.UpdateOptions{})
	return err
}

func (r *Rollout) owned(p *net.NetworkPolicy, uid types.UID) bool {
	return p.DeletionTimestamp == nil && p.Labels[scope] == string(uid) && p.Labels[managedBy] == Name && p.Annotations[installation] == string(r.uid)
}

// Wait for the entire release, including the current generation on upgrades.
// The readiness probe is backed by TPC's per-namespace reconciliation results.
func (r *Rollout) waitController(ctx context.Context, k kubernetes.Interface) error {
	return waitReady(ctx, 3*time.Minute, "traffic controller", func(ctx context.Context) error {
		d, err := k.AppsV1().Deployments(Namespace).Get(ctx, Name, meta.GetOptions{})
		if err != nil {
			return err
		}
		if d.DeletionTimestamp != nil || d.Annotations[installation] != string(r.uid) || !helmOwned(d, Chart, Namespace) || d.Spec.Template.Spec.ServiceAccountName != Name || len(d.Spec.Template.Spec.Containers) != 1 || d.Spec.Template.Spec.Containers[0].Image != r.image {
			return errors.New("unverified traffic controller")
		}
		st := d.Status
		if d.Generation < 1 || st.ObservedGeneration != d.Generation || st.Replicas != 1 || st.UpdatedReplicas != 1 || st.AvailableReplicas != 1 || st.ReadyReplicas != 1 {
			return errors.New("waiting for current traffic controller rollout")
		}
		return nil
	})
}

// Optional GPU installations and runtime workloads are independent of the
// controller release. Check the specific namespace and its current isolation.
func (r *Rollout) Wait(ctx context.Context, k kubernetes.Interface, name string, uid types.UID) error {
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
		if name == "os-gpu" {
			p, err := k.NetworkingV1().NetworkPolicies(name).Get(ctx, "others-np", meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			return r.owned(p, uid) && p.Annotations["access.olares.io/network-revision"] == string(uid), nil
		}
		cm, err := k.CoreV1().ConfigMaps(Namespace).Get(ctx, "network-"+name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if cm.DeletionTimestamp != nil || cm.Annotations[installation] != string(r.uid) || cm.UID == "" || cm.ResourceVersion == "" {
			return false, errors.New("network inventory replaced")
		}
		if r.workloads[name] == uid && ns.Annotations[runtimeTenant] == "" {
			const workloadKey = "access.olares.io/workload-uid"
			ref := meta.OwnerReference{APIVersion: "v1", Kind: "Namespace", Name: name, UID: uid}
			if cm.Labels[workloadKey] == "" || cm.Labels[workloadKey] != cm.Annotations[workloadKey] || len(cm.OwnerReferences) != 1 || cm.OwnerReferences[0] != ref {
				return false, errors.New("unverified workload inventory")
			}
		}
		// Only the upgrade cutover needs to prove that no old writer's
		// grants survived. Do not interpret service names, selectors or ports.
		list, err := k.NetworkingV1().NetworkPolicies(name).List(ctx, meta.ListOptions{})
		if err != nil {
			return false, err
		}
		if len(list.Items) == 0 || list.Continue != "" || list.RemainingItemCount != nil && *list.RemainingItemCount != 0 {
			return false, nil
		}
		revision := string(cm.UID) + "/" + cm.ResourceVersion
		isolated := false
		for i := range list.Items {
			item := &list.Items[i]
			if !r.owned(item, uid) || item.Annotations["access.olares.io/network-revision"] != revision || item.Annotations["access.olares.io/network-count"] != strconv.Itoa(len(list.Items)) {
				return false, nil
			}
			isolated = isolated || item.Name == "others-np"
		}
		return isolated, nil
	})
	if err != nil {
		return fmt.Errorf("traffic isolation incomplete in %s: %w", name, err)
	}
	return nil
}
