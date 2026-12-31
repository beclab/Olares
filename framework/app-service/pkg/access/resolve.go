package access

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	apps "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

const Installation = Group + "/network-installation"
const RequestRevisionKey = Group + "/request-revision"
const RequestDigestKey = Group + "/request-digest"
const ReceiverNamespaceKey = Group + "/receiver-namespace"

func (r Registry) VerifyExecutor(ctx context.Context, installation, executor types.UID) (*core.Namespace, error) {
	ns, err := r.Client.CoreV1().Namespaces().Get(ctx, Namespace, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if installation == "" || executor == "" || ns.UID != installation || ns.DeletionTimestamp != nil {
		return nil, fmt.Errorf("replaced access installation")
	}
	sa, err := r.Client.CoreV1().ServiceAccounts(Namespace).Get(ctx, Executor, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if sa.UID != executor || sa.DeletionTimestamp != nil || sa.Annotations[Installation] != string(installation) {
		return nil, fmt.Errorf("unbound executor")
	}
	return ns, nil
}

// ResolveApplication uses only named reads. No User or tenant UID is written
// to the namespace or application. Both generations are included in review.
func (r Registry) ResolveApplication(ctx context.Context, req *unstructured.Unstructured, installation types.UID) (Application, error) {
	var zero Application
	if !Current(req, "AppAccessRequest") || installation == "" {
		return zero, fmt.Errorf("invalid request")
	}
	src, _, err := unstructured.NestedStringMap(req.Object, "spec", "source")
	name := stringAt(req, "spec", "targetRef")
	if err != nil || len(src) != 3 || len(validation.IsDNS1123Label(src["namespace"])) != 0 || len(validation.IsDNS1123Subdomain(src["application"])) != 0 ||
		len(validation.IsDNS1123Subdomain(src["serviceAccount"])) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return zero, fmt.Errorf("invalid request references")
	}
	set, err := r.Read(ctx, "appcapabilitysets", name)
	if err != nil {
		return zero, err
	}
	target, err := PublishedReceiver(set)
	if err != nil {
		return zero, err
	}
	if Standalone(req) && (!Standalone(set) || target.Namespace == src["namespace"] || req.GetLabels()[ReceiverNamespaceKey] != target.Namespace) {
		return zero, fmt.Errorf("receiver namespace mismatch")
	}
	readNS := func(name string) (*core.Namespace, error) {
		n, err := r.Client.CoreV1().Namespaces().Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return nil, err
		}
		if n.UID == "" || n.Status.Phase != core.NamespaceActive || n.DeletionTimestamp != nil || n.Annotations[Installation] != string(installation) || n.Labels[Group+"/network-uid"] != string(n.UID) {
			return nil, fmt.Errorf("inactive namespace")
		}
		return n, nil
	}
	ns, err := readNS(src["namespace"])
	if err != nil {
		return zero, err
	}
	src["serviceAccount"] = accountName(ns.Name, src["serviceAccount"])
	if src["serviceAccount"] == "default" && !Standalone(req) {
		return zero, ErrSourceNotAllowed
	}
	owner := ns.Labels["bytetrade.io/ns-owner"]
	platform := Standalone(req) && owner == "" && requestPlatform(ns.Name, src["application"], src["serviceAccount"])
	if platform && !platformIdentity(ns.Name, src["application"], src["serviceAccount"]) &&
		(ns.Annotations[Group+"/network-role"] != "peer" && ns.Name != "os-protected" ||
			ns.Labels["app.kubernetes.io/managed-by"] != "Helm" || ns.Annotations["meta.helm.sh/release-name"] != "settings" ||
			ns.Annotations["meta.helm.sh/release-namespace"] != "default") {
		return zero, ErrSourceNotAllowed
	}
	if !platform && len(validation.IsDNS1123Label(owner)) != 0 {
		return zero, fmt.Errorf("unknown owner")
	}
	dst, err := readNS(target.Namespace)
	if err != nil {
		return zero, err
	}
	if dst.UID != target.NamespaceUID || !platform && dst.Labels["bytetrade.io/ns-owner"] != owner && !(strings.HasPrefix(dst.Name, "os-") && dst.Labels["bytetrade.io/ns-owner"] == "") {
		return zero, fmt.Errorf("receiver outside tenant")
	}
	live, err := r.Receiver(ctx, set, dst.UID)
	if err != nil {
		return zero, err
	}
	if !reflect.DeepEqual(live.Pin(), target.Pin()) {
		return zero, fmt.Errorf("stale receiver")
	}
	if platform {
		if strings.HasPrefix(req.GetName(), "install-") || dst.Labels["bytetrade.io/ns-owner"] == "" {
			return zero, fmt.Errorf("expected an application receiver")
		}
		src["namespaceType"] = "Platform"
		caller, err := r.Source(ctx, ns.Name, ns.UID, src)
		if err != nil {
			return zero, err
		}
		// Platform applications have no tenant ApplicationManager. Bind the
		// review to the actual destination tenant and the platform controller.
		user, err := r.Dynamic.Resource(iam.SchemeGroupVersion.WithResource("users")).Get(ctx, dst.Labels["bytetrade.io/ns-owner"], meta.GetOptions{})
		if err != nil {
			return zero, err
		}
		if user.GetUID() == "" || user.GetDeletionTimestamp() != nil || user.GetName() != dst.Labels["bytetrade.io/ns-owner"] {
			return zero, fmt.Errorf("invalid receiver tenant")
		}
		a := Application{Request: req, Set: set, Target: target, Source: caller.Instance, Selector: caller.Selector, OwnerUID: user.GetUID(), ManagerUID: caller.Instance.WorkloadUID}
		return a, a.validate()
	}
	user, err := r.Dynamic.Resource(iam.SchemeGroupVersion.WithResource("users")).Get(ctx, owner, meta.GetOptions{})
	if err != nil {
		return zero, err
	}
	if user.GetUID() == "" || user.GetName() != owner || user.GetDeletionTimestamp() != nil {
		return zero, fmt.Errorf("invalid owner")
	}
	key := apps.AppResourceName(src["application"], ns.Name)
	if strings.HasPrefix(req.GetName(), "install-") {
		registered, err := r.Dynamic.Resource(Applications).Get(ctx, key, meta.GetOptions{})
		if err != nil {
			return zero, err
		}
		revision := req.GetAnnotations()[RequestRevisionKey]
		if revision == "" || registered.GetAnnotations()[RequestRevisionKey] != revision || string(registered.GetUID()) != req.GetAnnotations()[Group+"/source-uid"] || req.GetLabels()[ReceiverNamespaceKey] != target.Namespace {
			return zero, fmt.Errorf("withdrawn provider registration")
		}
	}
	manager, err := r.Dynamic.Resource(apps.GroupVersion.WithResource("applicationmanagers")).Get(ctx, key, meta.GetOptions{})
	if err != nil {
		return zero, err
	}
	if manager.GetUID() == "" || manager.GetDeletionTimestamp() != nil || stringAt(manager, "spec", "appOwner") != owner || stringAt(manager, "spec", "appNamespace") != ns.Name || stringAt(manager, "spec", "appName") != src["application"] {
		return zero, fmt.Errorf("invalid application manager")
	}
	if ns.Name == "user-space-"+owner {
		src["namespaceType"] = "UserSpace"
	}
	caller, err := r.Source(ctx, ns.Name, ns.UID, src)
	if err != nil {
		return zero, err
	}
	if caller.Instance.Owner != owner {
		return zero, fmt.Errorf("caller owner mismatch")
	}
	a := Application{Request: req, Set: set, Target: target, Source: caller.Instance, Selector: caller.Selector, OwnerUID: user.GetUID(), ManagerUID: manager.GetUID()}
	return a, a.validate()
}
