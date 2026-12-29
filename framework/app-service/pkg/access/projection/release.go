package projection

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
	if w.tenants != nil {
		dynamic, err := w.tenants(ctx)
		if err != nil {
			return err
		}
		for name, uid := range dynamic {
			if prior := plan.Sources[name]; prior != "" && prior != uid {
				return fmt.Errorf("tenant identity changed")
			}
			plan.Sources[name] = uid
		}
	}
	catalog := w.digests[plan.Namespace]
	for _, key := range slices.Sorted(maps.Keys(catalog)) {
		kind, name, ok := strings.Cut(key, "/")
		if !ok || name == "" || kind != "AppAccessPolicy" && kind != "AppCapabilitySet" {
			return fmt.Errorf("invalid declaration key")
		}
		// The scoped informer only nominates candidates. enroll reads the
		// current CR from the API server and rechecks its owner, UID and spec.
		o := new(unstructured.Unstructured)
		o.SetAPIVersion(access.Group + "/" + access.Version)
		o.SetKind(kind)
		err := w.declarations.Get(ctx, client.ObjectKey{Namespace: access.Namespace, Name: name}, o)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		pin := Pin{Kind: kind, Name: name, UID: o.GetUID(), Hash: catalog[key]}
		if !pin.matches(o, w.Installation) {
			continue
		}
		if kind == "AppCapabilitySet" {
			var l Listener
			if access.Published(o) {
				receiver, e := access.PublishedReceiver(o)
				if e != nil || receiver.Namespace != plan.Namespace || receiver.NamespaceUID != plan.UID {
					continue
				}
				l = Listener{Namespace: plan.Namespace, Workload: receiver.WorkloadUID, Port: receiver.TargetPort, Selector: receiver.Selector}
			} else {
				l, err = receiverListener(ctx, w.Registry.Client, plan.Namespace, o)
				if err != nil {
					continue
				}
			}
			if !slices.ContainsFunc(plan.Listeners, func(x Listener) bool { return x.Workload == l.Workload && x.Port == l.Port }) {
				plan.Listeners = append(plan.Listeners, l)
			}
		}
		plan.Pins = append(plan.Pins, pin)
	}
	return nil
}

func receiverListener(ctx context.Context, k kubernetes.Interface, ns string, o *unstructured.Unstructured) (Listener, error) {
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
	switch {
	case !helmOwned(obj, "os-framework", "os-framework"):
		return l, fmt.Errorf("%s: expected Helm owner os-framework/os-framework", ref)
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
	l.Workload, l.Selector = obj.GetUID(), sel.MatchLabels
	return l, nil
}
