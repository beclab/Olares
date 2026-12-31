package projection

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func helmOwned(obj meta.Object, name, namespace string) bool {
	a := obj.GetAnnotations()
	return a["meta.helm.sh/release-name"] == name && a["meta.helm.sh/release-namespace"] == namespace && obj.GetLabels()["app.kubernetes.io/managed-by"] == "Helm"
}

func (w Worker) resolve(ctx context.Context, plan *Installation) error {
	// Both informers are confined to os-app-access. Resolve sets first so a
	// missing target can never redirect a grant into another namespace.
	sets := map[string]bool{}
	for _, kind := range []string{"AppCapabilitySet", "AppAccessPolicy"} {
		var list unstructured.UnstructuredList
		list.SetAPIVersion(access.Group + "/" + access.Version)
		list.SetKind(kind + "List")
		if err := w.declarations.List(ctx, &list, client.InNamespace(access.Namespace)); err != nil {
			return access.InventoryError(kind+" list", err)
		}
		for n := range list.Items {
			o := &list.Items[n]
			if !ownedDeclaration(o, kind, w.Installation) {
				continue
			}
			if kind == "AppCapabilitySet" {
				if value(o, "spec", "target", "namespace") != plan.Namespace {
					continue
				}
				sets[o.GetName()] = true
				if access.Standalone(o) {
					plan.Pins = append(plan.Pins, o)
					continue
				}
				l, err := w.listener(ctx, plan, o)
				if access.RetryableAPIError(err) {
					return err
				}
				if err != nil && !LegacyTakeover(plan.Namespace) {
					plan.pending = true
					continue
				}
				if err == nil && !slices.ContainsFunc(plan.Listeners, func(x Listener) bool {
					return x.Workload == l.Workload && x.Port == l.Port
				}) {
					plan.Listeners = append(plan.Listeners, l)
				}
			} else if !sets[value(o, "spec", "system", "targetRef")] {
				continue
			}
			plan.Pins = append(plan.Pins, o)
		}
	}
	if w.tenants != nil && (LegacyTakeover(plan.Namespace) || slices.ContainsFunc(plan.Pins, func(o *unstructured.Unstructured) bool {
		return value(o, "spec", "system", "source", "namespaceType") == "UserSpace"
	})) {
		dynamic, err := w.tenants(ctx)
		if err != nil {
			return err
		}
		plan.tenants = dynamic
		for name, tenant := range dynamic {
			uid := tenant.UID
			if prior := plan.Sources[name]; prior != "" && prior != uid {
				return fmt.Errorf("tenant identity changed")
			}
			plan.Sources[name] = uid
		}
	}
	return nil
}

func (w Worker) listener(ctx context.Context, plan *Installation, o *unstructured.Unstructured) (Listener, error) {
	if !access.Published(o) {
		return receiverListener(ctx, w.Registry.Client, plan.Namespace, o)
	}
	receiver, err := access.PublishedReceiver(o)
	if err != nil || receiver.Namespace != plan.Namespace || receiver.NamespaceUID != plan.UID {
		return Listener{}, fmt.Errorf("invalid published receiver")
	}
	if !LegacyTakeover(plan.Namespace) {
		l, err := receiverListener(ctx, w.Registry.Client, plan.Namespace, o)
		if err != nil {
			return Listener{}, err
		}
		if l.Workload != receiver.WorkloadUID || l.Port != receiver.TargetPort || !maps.Equal(l.Selector, receiver.Selector) {
			return Listener{}, fmt.Errorf("replaced receiver workload")
		}
		return l, nil
	}
	return Listener{Namespace: plan.Namespace, Workload: receiver.WorkloadUID, Port: receiver.TargetPort, Selector: receiver.Selector}, nil
}

func receiverListener(ctx context.Context, k kubernetes.Interface, ns string, o *unstructured.Unstructured) (Listener, error) {
	return inspectListener(ctx, k, ns, o, nil)
}

func inspectListener(ctx context.Context, k kubernetes.Interface, ns string, o *unstructured.Unstructured, template *core.PodTemplateSpec) (Listener, error) {
	l := Listener{Namespace: ns}
	target, err := access.Target(o)
	if err != nil || target.Workload == nil || target.Namespace != ns {
		return l, fmt.Errorf("invalid receiver target")
	}
	kind, name := target.Workload.Kind, target.Workload.Name
	var tpl *core.PodTemplateSpec
	var sel *meta.LabelSelector
	var obj meta.Object
	switch kind {
	case "Deployment":
		w, e := k.AppsV1().Deployments(ns).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return l, e
		}
		obj, sel, tpl = w, w.Spec.Selector, &w.Spec.Template
	case "DaemonSet":
		w, e := k.AppsV1().DaemonSets(ns).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return l, e
		}
		obj, sel, tpl = w, w.Spec.Selector, &w.Spec.Template
	case "StatefulSet":
		w, e := k.AppsV1().StatefulSets(ns).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			return l, e
		}
		obj, sel, tpl = w, w.Spec.Selector, &w.Spec.Template
	default:
		return l, fmt.Errorf("invalid workload")
	}
	ref := fmt.Sprintf("%s %s/%s", kind, ns, name)
	if LegacyTakeover(ns) {
		if !helmOwned(obj, "os-framework", "os-framework") {
			return l, fmt.Errorf("%s: expected Helm owner os-framework/os-framework", ref)
		}
	} else if err := verifyRelease(ctx, k, target, obj, tpl); err != nil {
		return l, err
	}
	switch {
	case obj.GetUID() == "":
		return l, fmt.Errorf("%s: missing UID", ref)
	case obj.GetDeletionTimestamp() != nil:
		return l, fmt.Errorf("%s: workload is deleting", ref)
	case sel == nil || len(sel.MatchLabels) == 0 || len(sel.MatchExpressions) > 0:
		return l, fmt.Errorf("%s: expected a non-empty matchLabels-only selector", ref)
	}
	// Numeric deny listeners also cover workloads that omit containerPort.
	l.Port = target.TargetPort.IntVal
	if target.TargetPort.Type == intstr.String {
		l.Port, err = access.ContainerPort(tpl.Spec.Containers, target.TargetPort)
		if err != nil {
			return l, fmt.Errorf("%s: %w", ref, err)
		}
	}
	if template != nil {
		*template = *tpl
	}
	l.Workload, l.Selector = obj.GetUID(), sel.MatchLabels
	return l, nil
}

// A central capability declaration cannot confer ownership of another
// release's Service, account or workload. Never nominate Linkerd itself.
func verifyRelease(ctx context.Context, k kubernetes.Interface, t access.TargetSpec, obj meta.Object, tpl *core.PodTemplateSpec) error {
	ns := t.Namespace
	release := obj.GetAnnotations()["meta.helm.sh/release-name"]
	scope := obj.GetAnnotations()["meta.helm.sh/release-namespace"]
	shared := t.Account == "default"
	if release == "" || !helmOwned(obj, release, scope) || tpl.Spec.HostNetwork ||
		tpl.Spec.ServiceAccountName != t.Account && !(shared && tpl.Spec.ServiceAccountName == "") ||
		!shared && tpl.Annotations["linkerd.io/inject"] != "enabled" ||
		tpl.Labels["linkerd.io/control-plane-component"] != "" || ns == "os-mesh" && release == "linkerd" {
		return fmt.Errorf("unverified receiver workload")
	}
	space, err := k.CoreV1().Namespaces().Get(ctx, ns, meta.GetOptions{})
	if err != nil {
		return err
	}
	if name := space.Labels[constants.ApplicationNameLabel]; name != "" && name != release {
		return fmt.Errorf("receiver application changed")
	}
	if scope != ns && !(strings.HasPrefix(ns, "os-") && release == "os-framework" && scope == "os-framework") &&
		!(ns == "os-gpu" && release == "hami" && scope == "kube-system") {
		return fmt.Errorf("foreign receiver release")
	}
	svc, err := k.CoreV1().Services(ns).Get(ctx, t.Service, meta.GetOptions{})
	if err != nil {
		return err
	}
	sa, err := k.CoreV1().ServiceAccounts(ns).Get(ctx, t.Account, meta.GetOptions{})
	if err != nil {
		return err
	}
	if shared && (space.Annotations["linkerd.io/inject"] != "enabled" && tpl.Annotations["linkerd.io/inject"] != "enabled" || release != obj.GetName() || tpl.Annotations["linkerd.io/inject"] == "disabled") {
		return fmt.Errorf("unverified application receiver")
	}
	// Stage original gateway permissions before rolling the proxy to deny.
	if name := space.Labels[constants.ApplicationNameLabel]; name != "" && name == obj.GetName() && t.Workload.Kind == "Deployment" && canEnroll(space, tpl) {
		if tpl.Annotations == nil {
			tpl.Annotations = map[string]string{}
		}
		tpl.Annotations[access.GatewayEntry] = string(obj.GetUID())
	}
	// This is a private API snapshot. Honor a namespace deny when deciding
	// whether the workload previously admitted gateway traffic.
	if space.Annotations[inboundPolicy] == "deny" && tpl.Annotations[inboundPolicy] == "" {
		if tpl.Annotations == nil {
			tpl.Annotations = map[string]string{}
		}
		tpl.Annotations[inboundPolicy] = "deny"
	}
	if !helmOwned(svc, release, scope) || !shared && !helmOwned(sa, release, scope) {
		return fmt.Errorf("receiver resources belong to different releases")
	}
	return nil
}
