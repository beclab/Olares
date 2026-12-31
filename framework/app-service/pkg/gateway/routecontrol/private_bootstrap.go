package routecontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/sharedreceiver"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	reg "k8s.io/api/admissionregistration/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const privatePort int32 = 18441
const leaseAnnotation = access.Group + "/receiver-until"
const sharedInstall = mesh.SharedInstallationAnnotation

var errPrivateRelease = errors.New("unverified Shared receiver")

func applicationNamespace(ns string) bool {
	return ns != "" && !strings.HasPrefix(ns, "os-") && !strings.HasPrefix(ns, "user-") && !strings.HasPrefix(ns, "kube-") && ns != "default"
}

// InjectPrivate reports whether admission should mark the Pod as a Shared
// entrance. Only private entrances need an additional receiver.
func InjectPrivate(ctx context.Context, c client.Reader, namespace string, pod *core.Pod) (bool, error) {
	if os.Getenv(privateKeyEnv) == "" {
		return false, nil
	}

	var ns core.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: namespace}, &ns); err != nil {
		return false, err
	}
	m, cfg, err := privateManager(ctx, c, &ns)
	if err != nil {
		return false, err
	}
	copy := pod.DeepCopy()
	copy.Namespace = namespace
	d, source, err := podReceiver(ctx, c, &ns, m, cfg, copy)
	if err != nil {
		return false, err
	}
	if d == nil {
		return source != nil, nil
	}
	if os.Getenv("TRAFFIC_SHARED_OBSERVER_IMAGE") == "" {
		return false, errPrivateRelease
	}
	tpl := &core.PodTemplateSpec{ObjectMeta: copy.ObjectMeta, Spec: copy.Spec}
	if err = d.Inject(tpl); err != nil {
		return false, err
	}
	pod.Spec = tpl.Spec
	pod.Labels = maps.Clone(pod.Labels)
	if pod.Labels == nil {
		pod.Labels = map[string]string{}
	}
	pod.Labels[receiverLabel] = "true"
	return true, nil
}

func privateManager(ctx context.Context, c client.Reader, ns *core.Namespace) (*app.ApplicationManager, *appcfg.ApplicationConfig, error) {
	owner, name := ns.Labels[security.NamespaceOwnerLabel], ns.Labels[constants.ApplicationNameLabel]
	if ns.UID == "" || !applicationNamespace(ns.Name) || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
		!appcfg.IsShared(ns) || name == "" || owner == "" || ns.Labels[constants.ApplicationInstallUserLabel] != owner {
		return nil, nil, errPrivateRelease
	}
	var m app.ApplicationManager
	if err := c.Get(ctx, client.ObjectKey{Name: app.AppResourceName(name, ns.Name)}, &m); err != nil {
		return nil, nil, err
	}
	var cfg appcfg.ApplicationConfig
	if m.UID == "" || m.DeletionTimestamp != nil || m.Spec.AppNamespace != ns.Name || m.Spec.AppOwner != owner || m.Spec.Type != app.App || m.Spec.AppName != name ||
		json.Unmarshal([]byte(m.Spec.Config), &cfg) != nil || !cfg.IsShared() {
		return nil, nil, errPrivateRelease
	}
	return &m, &cfg, nil
}

func podReceiver(ctx context.Context, c client.Reader, ns *core.Namespace, m *app.ApplicationManager, cfg *appcfg.ApplicationConfig, pod *core.Pod) (*sharedreceiver.Deployment, *core.Service, error) {
	// A browser-only Service may select different Pods from sharedEntrances.
	// Classify it for the same gateway-only transport, without granting API access.
	pin := os.Getenv("TRAFFIC_GUARD_UID")
	direct := pin != "" && ns.Annotations[sharedInstall] == pin && ns.Annotations[managerPin] == string(m.UID) &&
		pod.Spec.ServiceAccountName == "default" && !pod.Spec.HostNetwork
	if !direct && !slices.ContainsFunc(cfg.Entrances, needsPrivateReceiver) {
		return nil, nil, nil
	}
	var source *core.Service
	var entrance app.Entrance
	for _, e := range cfg.Entrances {
		var svc core.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: e.Host}, &svc); err != nil {
			return nil, nil, err
		}
		if len(svc.Spec.Selector) == 0 || !labels.SelectorFromSet(svc.Spec.Selector).Matches(labels.Set(pod.Labels)) {
			continue
		}
		if source != nil && !needsPrivateReceiver(e) && !needsPrivateReceiver(entrance) {
			continue
		}
		if source != nil || (needsPrivateReceiver(e) && !releaseObject(&svc, m.Spec.AppName)) {
			return nil, nil, errPrivateRelease
		}
		source, entrance = &svc, e
	}
	if source == nil {
		return nil, nil, nil
	}
	browser := !needsPrivateReceiver(entrance)
	if browser && (!direct || !releaseObject(source, m.Spec.AppName) || !sharedBrowserService(source)) {
		return nil, nil, nil
	}
	var selector map[string]string
	if _, err := backendController(ctx, c, pod, ns, m.Spec.AppName, &selector); err != nil {
		return nil, nil, err
	}
	if !browser && entranceAuthLevel(entrance.AuthLevel) != constants.AuthorizationLevelOfPrivate {
		return nil, nil, errPrivateRelease
	}
	var backend int32
	for _, p := range source.Spec.Ports {
		if p.Port != entrance.Port || p.Protocol != core.ProtocolTCP {
			continue
		}
		if browser {
			return nil, source, nil
		}
		backend = p.TargetPort.IntVal
		if p.TargetPort.Type == intstr.String {
			var err error
			backend, err = access.ContainerPort(pod.Spec.Containers, p.TargetPort)
			if err != nil {
				return nil, nil, err
			}
		} else if backend == 0 {
			backend = p.Port
		}
	}
	if browser {
		return nil, nil, nil
	}
	d, err := sharedreceiver.Bootstrap(source, entrance.Port, backend, privatePort, m.UID, pod.Spec.ServiceAccountName)
	if err == nil {
		err = bindObserver(ctx, c, d)
	}
	return d, source, err
}

// The bootstrap writer creates only a closed listener and never replaces an
// active configuration. A Service recreation must get a different mount.
func bootstrapPod(ctx context.Context, c client.Client, ns *core.Namespace, m *app.ApplicationManager, cfg *appcfg.ApplicationConfig, pod *core.Pod, pin types.UID) error {
	d, src, err := podReceiver(ctx, c, ns, m, cfg, pod)
	if err != nil || d == nil {
		return err
	}
	tpl := &core.PodTemplateSpec{ObjectMeta: pod.ObjectMeta, Spec: pod.Spec}
	if err := d.Inject(tpl); err != nil || len(tpl.Spec.InitContainers) != len(pod.Spec.InitContainers) {
		return errPrivateRelease
	}
	ref := meta.OwnerReference{APIVersion: "v1", Kind: "Service", Name: src.Name, UID: src.UID}
	id := meta.ObjectMeta{Name: d.Config.Name, Namespace: ns.Name, OwnerReferences: []meta.OwnerReference{ref}, Annotations: map[string]string{sharedInstall: string(pin), managerPin: string(m.UID)}}
	if err := bindPrivateRole(ctx, c, id, []rbac.PolicyRule{{
		APIGroups: []string{""}, Resources: []string{"configmaps"},
		ResourceNames: []string{d.Config.Name}, Verbs: []string{"get", "update"},
	}}); err != nil {
		return err
	}
	// Creating the volume first could let the Pod leave Pending before
	// a failed Service write has been retried.
	for _, obj := range []client.Object{&d.Service, &d.Config} {
		obj.SetOwnerReferences([]meta.OwnerReference{ref})
		obj.SetAnnotations(map[string]string{sharedInstall: string(pin), access.Group + "/manager": string(m.UID)})
		var live client.Object = &core.Service{}
		if obj == &d.Config {
			live = &core.ConfigMap{}
		}
		if err := c.Get(ctx, client.ObjectKeyFromObject(obj), live); apierrors.IsNotFound(err) {
			if err = c.Create(ctx, obj); err != nil {
				return err
			}
			continue
		} else if err != nil {
			return err
		}
		annotations := maps.Clone(live.GetAnnotations())
		if obj == &d.Config {
			delete(annotations, leaseAnnotation)
		}
		if live.GetDeletionTimestamp() != nil || live.GetUID() == "" || !maps.Equal(annotations, obj.GetAnnotations()) || !slices.Equal(live.GetOwnerReferences(), obj.GetOwnerReferences()) {
			return errPrivateRelease
		}
		switch v := live.(type) {
		case *core.ConfigMap:
			if v.Data["bootstrap.json"] != d.Config.Data["bootstrap.json"] || len(v.BinaryData) != 0 {
				return errPrivateRelease
			}
		case *core.Service:
			if !maps.Equal(v.Spec.Selector, d.Service.Spec.Selector) || !slices.Equal(v.Spec.Ports, d.Service.Spec.Ports) || v.Spec.Type != core.ServiceTypeClusterIP || v.Spec.PublishNotReadyAddresses || len(v.Spec.ExternalIPs) > 0 || v.Spec.ClusterIP == core.ClusterIPNone {
				return errPrivateRelease
			}
		}
	}
	return nil
}

const receiverLabel = "access.olares.io/shared-receiver"

func RunPrivateBootstrap(ctx context.Context, c client.Client) {
	pin := types.UID(os.Getenv("TRAFFIC_GUARD_UID"))
	if os.Getenv(privateKeyEnv) == "" || pin == "" || pin == "auto" {
		return
	}
	wait.UntilWithContext(ctx, func(ctx context.Context) {
		run, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		var control core.Namespace
		if c.Get(run, client.ObjectKey{Name: access.Namespace}, &control) != nil || control.UID != pin || control.DeletionTimestamp != nil {
			return
		}
		// One indexed list for the cluster instead of one list per namespace.
		// A Pod label is a scheduling hint only. Recheck ownership and injection.
		var pods core.PodList
		if c.List(run, &pods, client.MatchingLabels{receiverLabel: "true"}, client.MatchingFields{"status.phase": string(core.PodPending)}) != nil || pods.Continue != "" {
			return
		}
		grouped := map[string][]*core.Pod{}
		for i := range pods.Items {
			p := &pods.Items[i]
			if p.DeletionTimestamp == nil && applicationNamespace(p.Namespace) && slices.ContainsFunc(p.Spec.InitContainers, func(ctr core.Container) bool { return ctr.Name == "olares-mesh-receiver" }) {
				grouped[p.Namespace] = append(grouped[p.Namespace], p)
			}
		}
		for name, group := range grouped {
			var ns core.Namespace
			if c.Get(run, client.ObjectKey{Name: name}, &ns) != nil {
				continue
			}
			m, cfg, err := privateManager(run, c, &ns)
			if err != nil || ns.Annotations[sharedInstall] != string(pin) || ns.Annotations[managerPin] != string(m.UID) {
				continue
			}
			for _, p := range group {
				if bootstrapPod(run, c, &ns, m, cfg, p, pin) != nil {
					klog.Warning("Shared receiver bootstrap pending")
				}
			}
		}
	}, 15*time.Second)
}

// The webhook CA is public and already pinned by the access registration.
// Never accept a CA from a workload or a tenant ConfigMap.
func bindObserver(ctx context.Context, c client.Reader, d *sharedreceiver.Deployment) error {
	if os.Getenv("TRAFFIC_SHARED_OBSERVER_IMAGE") == "" {
		return nil
	}
	var guard reg.ValidatingWebhookConfiguration
	if err := c.Get(ctx, client.ObjectKey{Name: "requests.access.olares.io"}, &guard); err != nil {
		return err
	}
	if guard.UID == "" || guard.DeletionTimestamp != nil || len(guard.Webhooks) == 0 {
		return errPrivateRelease
	}
	config := guard.Webhooks[0].ClientConfig
	svc := config.Service
	if svc == nil || svc.Name != "app-admission" || svc.Namespace != authNamespace || config.URL != nil || len(config.CABundle) == 0 {
		return errPrivateRelease
	}
	d.ObserverCA = string(config.CABundle)
	return nil
}

func releaseObject(o meta.Object, release string) bool {
	return o.GetUID() != "" && o.GetDeletionTimestamp() == nil && o.GetLabels()["app.kubernetes.io/managed-by"] == "Helm" &&
		o.GetAnnotations()["meta.helm.sh/release-name"] == release && o.GetAnnotations()["meta.helm.sh/release-namespace"] == o.GetNamespace()
}

func receiverTemplate(t *core.PodTemplateSpec, selector *meta.LabelSelector, p *core.Pod, ns *core.Namespace) bool {
	account := t.Spec.ServiceAccountName
	if account == "" {
		account = "default"
	}
	inject := t.Annotations["linkerd.io/inject"]
	if inject == "" {
		inject = ns.Annotations["linkerd.io/inject"]
	}
	sel, err := meta.LabelSelectorAsSelector(selector)
	return !t.Spec.HostNetwork && inject == "enabled" && account == p.Spec.ServiceAccountName && err == nil && selector != nil && !sel.Empty() && sel.Matches(labels.Set(t.Labels)) && sel.Matches(labels.Set(p.Labels))
}

// Resolve each selected Pod through its controller chain, not a Pod label
// or the assumption that every entrance targets the primary Deployment.
func backendController(ctx context.Context, c client.Reader, p *core.Pod, space *core.Namespace, release string, selector *map[string]string) (types.UID, error) {
	ref := meta.GetControllerOf(p)
	if ref == nil || ref.APIVersion != "apps/v1" || ref.UID == "" {
		return "", fmt.Errorf("unowned backend Pod")
	}
	key := client.ObjectKey{Namespace: p.Namespace, Name: ref.Name}
	if ref.Kind == "ReplicaSet" {
		var rs apps.ReplicaSet
		if err := c.Get(ctx, key, &rs); err != nil {
			return "", err
		}
		ref = meta.GetControllerOf(&rs)
		if rs.DeletionTimestamp != nil || !meta.IsControlledBy(p, &rs) || ref == nil || ref.APIVersion != "apps/v1" || ref.Kind != "Deployment" || ref.UID == "" {
			return "", fmt.Errorf("unbound backend ReplicaSet")
		}
		key.Name = ref.Name
		var d apps.Deployment
		if err := c.Get(ctx, key, &d); err != nil {
			return "", err
		}
		if releaseObject(&d, release) && ref.UID == d.UID && receiverTemplate(&d.Spec.Template, d.Spec.Selector, p, space) {
			if len(d.Spec.Selector.MatchLabels) != 0 && len(d.Spec.Selector.MatchExpressions) == 0 {
				*selector = maps.Clone(d.Spec.Selector.MatchLabels)
			}
			return d.UID, nil
		}
	} else if ref.Kind == "StatefulSet" {
		var s apps.StatefulSet
		if err := c.Get(ctx, key, &s); err != nil {
			return "", err
		}
		if releaseObject(&s, release) && ref.UID == s.UID && receiverTemplate(&s.Spec.Template, s.Spec.Selector, p, space) {
			if len(s.Spec.Selector.MatchLabels) != 0 && len(s.Spec.Selector.MatchExpressions) == 0 {
				*selector = maps.Clone(s.Spec.Selector.MatchLabels)
			}
			return s.UID, nil
		}
	}
	return "", fmt.Errorf("foreign backend controller")
}
