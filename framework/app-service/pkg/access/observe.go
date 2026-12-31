package access

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// Evidence binds a verified proxy to its current container, including
// native sidecars. A Pod UID alone survives a proxy restart.
type Evidence map[types.UID]string

// ReadyProxy requires full interception for a protected backend.
func ReadyProxy(p *core.Pod) bool { return p != nil && Evidence(nil).receiverReady(p) }

// ReadySharedProxy checks the actual EndpointSlice port used by a shared
// HTTP route. An unresolved port cannot attest to coverage if ingress skips exist.
func ReadySharedProxy(p *core.Pod, port int32) bool {
	return p != nil && podReady(p) && applicationPorts(p, port, 0, 0) && Evidence(nil).runningProxy(p)
}

// Application charts may opt individual ports out of interception. This
// never qualifies a skipped port for a grant or relaxes a platform binding.
func applicationPorts(p *core.Pod, inbound, service, target int32) bool {
	a := p.Annotations
	if a["config.linkerd.io/opaque-ports"] != "" || a["config.linkerd.io/skip-subnets"] != "" {
		return false
	}
	for _, direction := range []string{"inbound", "outbound"} {
		raw := a["config.linkerd.io/skip-"+direction+"-ports"]
		if raw == "" {
			continue
		}
		if len(raw) > 384 || direction == "inbound" && inbound < 0 {
			return false
		}
		for item := range strings.SplitSeq(raw, ",") {
			port, err := strconv.ParseUint(item, 10, 16)
			if err != nil || !validApplicationPort(int32(port)) || item[0] == '0' {
				return false
			}
			if direction == "inbound" && int32(port) == inbound ||
				direction == "outbound" && (int32(port) == service || int32(port) == target) {
				return false
			}
		}
	}
	return true
}

func (e Evidence) receiverReady(p *core.Pod) bool {
	return podReady(p) && e.proxyReady(p)
}

func (e Evidence) proxyReady(p *core.Pod) bool {
	return !bypassesProxy(p) && e.runningProxy(p)
}

func (e Evidence) runningProxy(p *core.Pod) bool {
	if e == nil {
		// Admission reserves the workload and its account. Verify actual injected
		// proxy configuration and the live container, including native sidecars.
		if p.UID == "" || p.Annotations["linkerd.io/proxy-version"] == "" || len(p.Spec.EphemeralContainers) > 0 {
			return false
		}
		proxy := func(c core.Container) bool {
			return c.Name == "linkerd-proxy" && c.RestartPolicy != nil && *c.RestartPolicy == core.ContainerRestartPolicyAlways && slices.ContainsFunc(c.Ports, func(port core.ContainerPort) bool {
				return port.ContainerPort == 4143 && port.Protocol == core.ProtocolTCP
			})
		}
		if !slices.ContainsFunc(p.Spec.InitContainers, proxy) || slices.ContainsFunc(p.Spec.Containers, func(c core.Container) bool { return c.Name == "linkerd-proxy" }) {
			return false
		}
	}
	if e != nil && e[p.UID] == "" || p.Labels["linkerd.io/control-plane-ns"] != "os-mesh" || p.Spec.HostNetwork || p.DeletionTimestamp != nil {
		return false
	}
	ready := func(s core.ContainerStatus) bool {
		return s.Name == "linkerd-proxy" && s.Ready && s.State.Running != nil && s.ContainerID != "" && (e == nil || s.ContainerID == e[p.UID])
	}
	return slices.ContainsFunc(p.Status.InitContainerStatuses, ready)
}

func bypassesProxy(p *core.Pod) bool {
	return bypassesTransport(p.Namespace, p.Spec.ServiceAccountName, p.Annotations)
}

func bypassesTransport(namespace, account string, annotations map[string]string) bool {
	for _, key := range []string{"skip-inbound-ports", "skip-outbound-ports", "skip-subnets", "opaque-ports"} {
		// SMB is the sole opaque Files port. Both HTTP listeners stay meshed.
		if key == "opaque-ports" && filesIdentity(namespace, account) && annotations["config.linkerd.io/opaque-ports"] == "445" {
			continue
		}
		// Gateway opaque inbound TLS listeners do not exempt any HTTP
		// backend or outbound port from proxy interception.
		if key == "opaque-ports" && namespace == "os-gateway" && account == "app-gateway-proxy" && annotations["config.linkerd.io/opaque-ports"] == "10080,19001,8443,9444" {
			continue
		}
		if annotations["config.linkerd.io/"+key] != "" {
			return true
		}
	}
	return false
}

func (i Instance) controls(ctx context.Context, k kubernetes.Interface, p *core.Pod) (bool, error) {
	owner := metav1.GetControllerOf(p)
	if owner == nil || owner.APIVersion != "apps/v1" || owner.UID == "" || owner.Name == "" {
		return false, nil
	}
	apps := k.AppsV1()
	if owner.Kind == "DaemonSet" {
		if owner.UID != i.WorkloadUID {
			return false, nil
		}
		ds, err := apps.DaemonSets(i.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
		return err == nil && ds.UID == i.WorkloadUID && ds.DeletionTimestamp == nil && ds.Spec.Template.Spec.ServiceAccountName == i.Account && ds.Spec.Template.Annotations["linkerd.io/inject"] == "enabled", absent(err, "apps", "daemonsets", owner.Name)
	}
	if owner.Kind == "ReplicaSet" {
		rs, err := apps.ReplicaSets(i.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
		if err != nil {
			return false, absent(err, "apps", "replicasets", owner.Name)
		}
		if rs.UID != owner.UID || rs.DeletionTimestamp != nil {
			return false, nil
		}
		owner = metav1.GetControllerOf(rs)
		if owner == nil || owner.Kind != "Deployment" || owner.APIVersion != "apps/v1" || owner.UID != i.WorkloadUID || owner.Name == "" {
			return false, nil
		}
		d, err := apps.Deployments(i.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
		return err == nil && d.UID == i.WorkloadUID && d.DeletionTimestamp == nil, absent(err, "apps", "deployments", owner.Name)
	}
	if owner.Kind != "StatefulSet" || owner.UID != i.WorkloadUID {
		return false, nil
	}
	sts, err := apps.StatefulSets(i.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
	return err == nil && sts.UID == i.WorkloadUID && sts.DeletionTimestamp == nil, absent(err, "apps", "statefulsets", owner.Name)
}

// ObserveApplication is limited to approved AppAccessRequests. System
// grants and capability providers always require complete interception.
func (i Instance) ObserveApplication(ctx context.Context, k kubernetes.Interface, selector map[string]string, e Evidence, dst Receiver) (Endpoints, bool, error) {
	if i.NamespaceType != "" || dst.Port <= 0 || dst.TargetPort <= 0 {
		return Endpoints{}, false, nil
	}
	return i.observe(ctx, k, selector, func(p *core.Pod) bool {
		return applicationPorts(p, 0, dst.Port, dst.TargetPort) && e.runningProxy(p)
	})
}

// Observe verifies a caller. Its proxy must be ready, but the application
// may need this grant to finish initialization and become ready itself.
func (i Instance) Observe(ctx context.Context, k kubernetes.Interface, selector map[string]string, e Evidence) (Endpoints, bool, error) {
	return i.observe(ctx, k, selector, e.proxyReady)
}

// Check every Pod using either the reserved selector or the dedicated account.
// A foreign Pod using only one of them invalidates the binding. Incomplete
// reads are never interpreted as revocations.
func (i Instance) observe(ctx context.Context, k kubernetes.Interface, selector map[string]string, ready func(*core.Pod) bool) (Endpoints, bool, error) {
	var live Endpoints
	if !i.complete() || len(selector) == 0 {
		return live, false, fmt.Errorf("incomplete workload registration")
	}
	ns, err := k.CoreV1().Namespaces().Get(ctx, i.Namespace, metav1.GetOptions{})
	if err != nil {
		return live, false, absent(err, "", "namespaces", i.Namespace)
	}
	if ns.UID != i.NamespaceUID || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive {
		return live, false, nil
	}
	sa, err := k.CoreV1().ServiceAccounts(i.Namespace).Get(ctx, i.Account, metav1.GetOptions{})
	if err != nil {
		return live, false, absent(err, "", "serviceaccounts", i.Account)
	}
	if sa.UID != i.AccountUID || sa.DeletionTimestamp != nil {
		return live, false, nil
	}
	pods, err := k.CoreV1().Pods(i.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil || !CompleteList(pods) {
		return live, false, InventoryError("pod inventory", err)
	}
	live.Namespace, live.Account = *ns, *sa
	live.MeshPods = map[types.UID]bool{}
	live.parents = map[types.UID]types.UID{}
	match := labels.SelectorFromSet(selector)
	for j := range pods.Items {
		p := &pods.Items[j]
		selected, uses := match.Matches(labels.Set(p.Labels)), p.Spec.ServiceAccountName == i.Account
		if !selected && !uses {
			continue
		}
		if !selected || !uses || p.Namespace != i.Namespace || !ready(p) {
			return Endpoints{}, false, nil
		}
		ok, err := i.controls(ctx, k, p)
		if !ok {
			return Endpoints{}, false, err
		}
		live.parents[metav1.GetControllerOf(p).UID] = i.WorkloadUID
		live.MeshPods[p.UID] = true
		live.Pods = append(live.Pods, *p)
	}
	return live, len(live.Pods) > 0, nil
}

func absent(err error, group, plural, name string) error {
	if MissingObject(err, group, plural, name) {
		return nil
	}
	return err
}

func (r Receiver) Observe(ctx context.Context, k kubernetes.Interface, e Evidence) (Endpoints, bool, error) {
	ready := e.receiverReady
	if r.Account == "default" {
		ready = func(p *core.Pod) bool {
			return podReady(p) && applicationPorts(p, -1, 0, 0) && e.runningProxy(p)
		}
	}
	live, ok, err := r.Instance.observe(ctx, k, r.Selector, ready)
	if err != nil || !ok {
		return Endpoints{}, false, err
	}
	svc, err := k.CoreV1().Services(r.Namespace).Get(ctx, r.Service, metav1.GetOptions{})
	if err != nil {
		return Endpoints{}, false, absent(err, "", "services", r.Service)
	}
	if svc.UID != r.ServiceUID || svc.DeletionTimestamp != nil {
		return Endpoints{}, false, nil
	}
	slices, err := k.DiscoveryV1().EndpointSlices(r.Namespace).List(ctx, metav1.ListOptions{LabelSelector: labels.Set{discovery.LabelServiceName: r.Service}.String()})
	if err != nil || !CompleteList(slices) {
		return Endpoints{}, false, InventoryError("endpoint inventory", err)
	}
	live.Service, live.Slices = *svc, slices.Items
	return live, true, nil
}

// AcceptedServer returns the name of the single Server parent of a verified, read-back
// route. Linkerd can omit observedGeneration. Only the initial generation has
// no previous spec whose acceptance could be mistaken for the current one.
func AcceptedServer(route *unstructured.Unstructured) string {
	if route == nil || route.GetDeletionTimestamp() != nil || route.GetGeneration() < 1 {
		return ""
	}
	spec, _ := route.Object["spec"].(map[string]any)
	refs, _ := spec["parentRefs"].([]any)
	if len(refs) != 1 {
		return ""
	}
	server := func(ref map[string]any) bool {
		return ref["group"] == "policy.linkerd.io" && ref["kind"] == "Server" &&
			(ref["namespace"] == nil || ref["namespace"] == route.GetNamespace()) &&
			ref["sectionName"] == nil && ref["port"] == nil
	}
	ref, _ := refs[0].(map[string]any)
	name, _ := ref["name"].(string)
	if name == "" || !server(ref) {
		return ""
	}
	status, _ := route.Object["status"].(map[string]any)
	parents, _ := status["parents"].([]any)
	accepted := false
	for _, raw := range parents {
		p, _ := raw.(map[string]any)
		parent, _ := p["parentRef"].(map[string]any)
		if p["controllerName"] != "linkerd.io/policy-controller" || !server(parent) || parent["name"] != name {
			continue
		}
		conditions, _ := p["conditions"].([]any)
		for _, raw := range conditions {
			c, _ := raw.(map[string]any)
			if c["type"] != "Accepted" {
				continue
			}
			gen, present := c["observedGeneration"]
			if !present {
				gen = int64(1)
			}
			if accepted || c["status"] != "True" || gen != route.GetGeneration() {
				return ""
			}
			accepted = true
		}
	}
	if accepted {
		return name
	}
	return ""
}
