package access

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// An installation request contains no authority. The trusted approval writer
// records the user's receipt separately. One immutable policy can consume it.
func issueInstallGrant(ctx context.Context, c client.Client, req *unstructured.Unstructured) error {
	if req.GetNamespace() != PolicyNamespace || !strings.HasPrefix(req.GetName(), "install-") || req.GetUID() == "" || req.GetDeletionTimestamp() != nil || value(req.Object, "status", "decision", "outcome") != RequestApproved || value(req.Object, "status", "decision", "approvalMode") != "" {
		return nil
	}
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(accessGVK("AppAccessPolicy"))
	policy.SetNamespace(PolicyNamespace)
	policy.SetName("request-" + string(req.GetUID()))
	if err := c.Get(ctx, client.ObjectKeyFromObject(policy), policy); !apierrors.IsNotFound(err) {
		return err
	}
	spec := objectMap(req.Object, "spec")
	owner := metav1.GetControllerOf(req)
	if owner == nil || owner.APIVersion != "app.bytetrade.io/v1alpha1" || owner.Kind != "Application" || string(owner.UID) != value(spec, "installTransactionId") {
		return fmt.Errorf("install request has no bound source Application")
	}
	appKind := schema.GroupVersionKind{Group: "app.bytetrade.io", Version: "v1alpha1", Kind: "Application"}
	sourceApp, err := boundObject(ctx, c, "", appKind, objectBinding{owner.Name, string(owner.UID)})
	if err != nil {
		return err
	}
	target := objectMap(spec, "target")
	targetApp, err := boundObject(ctx, c, "", appKind, bindingRef(target, "instanceRef"))
	if err != nil {
		return err
	}
	source, _, err := instanceWorkload(ctx, c, sourceApp)
	if err != nil {
		return err
	}
	source["release"] = objectMap(spec, "sourceRelease")
	source["requestDigest"] = value(spec, "requestDigest")
	dst, workload, err := instanceWorkload(ctx, c, targetApp)
	if err != nil {
		return err
	}
	if bindingRef(dst, "namespaceRef") != bindingRef(target, "namespaceRef") {
		return fmt.Errorf("provider namespace has changed")
	}
	target["workload"] = dst["workload"]
	target["serviceAccount"] = dst["serviceAccount"]
	catalog, err := boundObject(ctx, c, PolicyNamespace, accessGVK("AppCapabilitySet"), bindingRef(target, "capabilitySetRef"))
	if err != nil {
		return err
	}
	cap, err := selectCapability(catalog.Object, value(target, "capabilityId"))
	if err != nil {
		return err
	}
	service, err := installedServicePort(ctx, c, bindingRef(target, "namespaceRef").Name, cap, workload)
	if err != nil {
		return err
	}
	target["service"] = service
	decision := objectMap(req.Object, "status", "decision")
	binding := map[string]any{"source": source, "target": target, "requestRef": instanceRef(req), "accessScope": objectMap(spec, "accessScope"),
		"consent": map[string]any{"userId": value(decision, "actorUserId"), "confirmedAt": value(decision, "decidedAt"), "receiptId": value(decision, "receiptId"), "intentDigest": value(decision, "intentDigest"), "intentDigestVersion": value(decision, "intentDigestVersion")}}
	verify := boundPolicy{source: source, target: target, binding: binding, scope: objectMap(spec, "accessScope"), policy: PolicySpec{RouteMode: RouteModeDirect, Namespace: bindingRef(target, "namespaceRef").Name}}
	if value(verify.scope, "delivery") != RouteModeDirect {
		return fmt.Errorf("installer request requires direct delivery")
	}
	if err := verify.resolve(ctx, c); err != nil {
		return err
	}
	policy.Object["spec"] = map[string]any{"desiredState": DesiredActive, "binding": binding}
	if err := c.Create(ctx, policy); !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

func instanceRef(o client.Object) map[string]any {
	return map[string]any{"name": o.GetName(), "uid": string(o.GetUID())}
}

func instanceWorkload(ctx context.Context, c client.Reader, app *unstructured.Unstructured) (map[string]any, *unstructured.Unstructured, error) {
	ns := value(app.Object, "spec", "namespace")
	var space corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: ns}, &space); err != nil {
		return nil, nil, err
	}
	var workload *unstructured.Unstructured
	for _, kind := range []string{"Deployment", "StatefulSet"} {
		u := &unstructured.Unstructured{}
		u.SetAPIVersion("apps/v1")
		u.SetKind(kind)
		err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: value(app.Object, "spec", "deployment")}, u)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if workload != nil || u.GetDeletionTimestamp() != nil || u.GetUID() == "" {
			return nil, nil, fmt.Errorf("ambiguous or unavailable instance workload")
		}
		workload = u
	}
	if workload == nil {
		return nil, nil, fmt.Errorf("installed workload is missing")
	}
	var sa corev1.ServiceAccount
	if err := c.Get(ctx, client.ObjectKey{Name: value(workload.Object, "spec", "template", "spec", "serviceAccountName"), Namespace: ns}, &sa); err != nil {
		return nil, nil, err
	}
	ref := instanceRef(workload)
	ref["kind"] = workload.GetKind()
	return map[string]any{"instanceRef": instanceRef(app), "namespaceRef": instanceRef(&space), "workload": ref, "serviceAccount": instanceRef(&sa)}, workload, nil
}

func installedServicePort(ctx context.Context, c client.Reader, ns string, cap map[string]any, workload *unstructured.Unstructured) (map[string]any, error) {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion("v1")
	u.SetKind("Service")
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: value(cap, "serviceKey")}, u); err != nil {
		return nil, err
	}
	ports, _, err := unstructured.NestedSlice(u.Object, "spec", "ports")
	if err != nil {
		return nil, err
	}
	containers, _, err := unstructured.NestedSlice(workload.Object, "spec", "template", "spec", "containers")
	if err != nil {
		return nil, err
	}
	var found map[string]any
	for _, p := range ports {
		s, _ := p.(map[string]any)
		if s["name"] != cap["portName"] {
			continue
		}
		for _, container := range containers {
			entry, _ := container.(map[string]any)
			ports, _, _ := unstructured.NestedSlice(entry, "ports")
			for _, p := range ports {
				port, _ := p.(map[string]any)
				ref := instanceRef(u)
				ref["servicePort"] = s["port"]
				ref["containerPort"] = port["containerPort"]
				if _, err := boundPort(map[string]any{"service": ref}, u.Object, workload.Object, value(cap, "portName")); err != nil {
					continue
				}
				if found != nil && ref["containerPort"] != found["containerPort"] {
					return nil, fmt.Errorf("ambiguous receiver port")
				}
				found = ref
			}
		}
	}
	if found == nil {
		return nil, fmt.Errorf("reviewed service port does not resolve to the workload")
	}
	return found, nil
}
