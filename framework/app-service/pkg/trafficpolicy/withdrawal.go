package trafficpolicy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	netv1 "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

// WithdrawPlatform is a negative-only reconciliation. It enumerates the
// enforcement APIs, never the missing or untrusted catalog. Run only after
// the ordinary manager has drained and before restoring any publishers.
func WithdrawPlatform(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface) error {
	var pending error
	for _, kind := range []string{"AuthorizationPolicy", "Server"} {
		resource, err := frameworkmesh.Resource(kind)
		if err != nil {
			return err
		}
		list, err := dc.Resource(resource).List(ctx, meta.ListOptions{LabelSelector: catalog.OwnerLabel + "=" + catalog.Owner})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			pending = errors.Join(pending, err)
			continue
		}
		for i := range list.Items {
			o := &list.Items[i]
			owned, err := delegated(ctx, kube, o)
			if err != nil {
				pending = errors.Join(pending, err)
				continue
			}
			if !owned {
				klog.Warningf("cannot verify managed %s %s/%s during withdrawal", kind, o.GetNamespace(), o.GetName())
				continue
			}
			api := dc.Resource(resource).Namespace(o.GetNamespace())
			if kind == "Server" {
				mode, _, _ := unstructured.NestedString(o.Object, "spec", "accessPolicy")
				if mode == "deny" {
					continue
				}
				if err = unstructured.SetNestedField(o.Object, "deny", "spec", "accessPolicy"); err == nil {
					_, err = api.Update(ctx, o, meta.UpdateOptions{})
				}
			} else {
				uid, rv := o.GetUID(), o.GetResourceVersion()
				err = api.Delete(ctx, o.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
				if err == nil {
					_, err = api.Get(ctx, o.GetName(), meta.GetOptions{})
					if err == nil {
						err = fmt.Errorf("mesh authorization removal pending")
					}
				}
			}
			if err != nil && !apierrors.IsNotFound(err) {
				pending = errors.Join(pending, err)
			}
		}
	}
	pending = errors.Join(pending, closeTransport(ctx, kube))
	if pending != nil {
		return pending
	}
	return invalidateSystem(ctx, dc)
}

func delegated(ctx context.Context, kube kubernetes.Interface, o *unstructured.Unstructured) (bool, error) {
	if o.GetLabels()[catalog.OwnerLabel] != catalog.Owner || o.GetUID() == "" || o.GetResourceVersion() == "" || o.GetAnnotations()["meta.helm.sh/release-name"] != "" {
		return false, nil
	}
	refs := o.GetOwnerReferences()
	if len(refs) == 0 {
		switch o.GetLabels()[frameworkmesh.MigratedLabel] {
		case "auth-backend", frameworkmesh.FrameworkRecord:
			return o.GetNamespace() == "os-framework", nil
		case frameworkmesh.PlatformRecord:
			return o.GetNamespace() == "os-platform", nil
		}
	}
	if len(refs) != 1 || refs[0].Kind != "RoleBinding" || !strings.HasPrefix(refs[0].Name, "olares-mesh-") {
		return false, nil
	}
	b, err := kube.RbacV1().RoleBindings(o.GetNamespace()).Get(ctx, refs[0].Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return ownsReleaseObject(o, bindingOwner(b)) && b.UID != "" && b.RoleRef == (rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: meshWriter}) &&
		len(b.Subjects) == 1 && b.Subjects[0] == (rbac.Subject{Kind: "ServiceAccount", Name: catalog.Owner, Namespace: "kube-system"}), nil
}

func managedIngress(p *netv1.NetworkPolicy) bool {
	if p.UID == "" || p.ResourceVersion == "" || len(p.Spec.Ingress) == 0 || len(p.Spec.Egress) != 0 || len(p.Spec.PolicyTypes) != 1 || p.Spec.PolicyTypes[0] != netv1.PolicyTypeIngress || p.Annotations["meta.helm.sh/release-name"] != "" {
		return false
	}
	if p.Labels[catalog.OwnerLabel] == catalog.Owner {
		if p.Labels[catalog.ComponentLabel] == catalog.ReceiverComponent {
			owner := meta.GetControllerOf(p)
			return len(p.OwnerReferences) == 1 && owner != nil && owner.Kind == "Service" && owner.APIVersion == "v1" && owner.UID != ""
		}
		return len(p.OwnerReferences) == 0 && p.Labels[catalog.PolicyClassLabel] == "mesh-authorization" && strings.HasPrefix(p.Name, catalog.Prefix)
	}
	return p.Labels[catalog.OwnerLabel] == security.RouteControlManagedByValue && p.Labels[catalog.PolicyClassLabel] == "platform-dependency" &&
		p.Namespace == "os-protected" && p.Name == "olares-platform-integration-infisical-ingress" && len(p.OwnerReferences) == 0
}

func closeTransport(ctx context.Context, kube kubernetes.Interface) error {
	list, err := kube.NetworkingV1().NetworkPolicies("").List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	deny := map[string]bool{}
	for i := range list.Items {
		p := &list.Items[i]
		if p.Name == catalog.NamespaceDenyIngress && catalog.IsDeny(p) {
			deny[p.Namespace] = true
		}
	}
	var pending error
	for i := range list.Items {
		p := &list.Items[i]
		if !managedIngress(p) {
			continue
		}
		if !deny[p.Namespace] {
			pending = errors.Join(pending, fmt.Errorf("cannot remove last isolation boundary in %s", p.Namespace))
			continue
		}
		api := kube.NetworkingV1().NetworkPolicies(p.Namespace)
		err = api.Delete(ctx, p.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}})
		if err == nil {
			_, err = api.Get(ctx, p.Name, meta.GetOptions{})
			if err == nil {
				err = fmt.Errorf("transport withdrawal pending")
			}
		}
		if !apierrors.IsNotFound(err) {
			pending = errors.Join(pending, err)
		}
	}
	return pending
}

// SystemDefault receipts and ordinary Withdrawn receipts have different
// owners. Invalidate only the former after checking both enforcement APIs.
func invalidateSystem(ctx context.Context, dc dynamic.Interface) error {
	api := dc.Resource(accessAPI.WithResource("appaccesspolicies")).Namespace(accessNamespace)
	list, err := api.List(ctx, meta.ListOptions{LabelSelector: systemTargetLabel})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var states []systemObservation
	for i := range list.Items {
		o := &list.Items[i]
		_, system, _ := unstructured.NestedMap(o.Object, "spec", "binding", "systemRuleRef")
		relation, _, _ := unstructured.NestedString(o.Object, "spec", "binding", "accessScope", "relation")
		if !system || relation != "SystemDefault" || !strings.HasPrefix(o.GetName(), "system-") {
			continue
		}
		states = append(states, systemObservation{o, false, "UnverifiedSelection"})
	}
	return (&releaseMeshReconciler{api: dc}).observeSystem(ctx, states)
}
