package sharedreceiver

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const (
	containerName = "olares-mesh-receiver"
	maskName      = containerName + "-no-token"
	tokenPath     = "/var/run/secrets/kubernetes.io/serviceaccount"
	mount         = "/etc/olares-user"
	image         = "envoyproxy/envoy:distroless-v1.38.0"
)

// Deployment is constructed by the trusted reconciler, never decoded from
// workload annotations. The original application Service remains unchanged.
type Deployment struct {
	ObserverCA string
	Service    core.Service
	Config     core.ConfigMap
	account    string
	listen     int32
	backend    int32
	target     intstr.IntOrString
}

// Prepare snapshots a private, single-backend registration. It does not grant
// network access or mark a receiver ready.
func (b Binding) Prepare(now time.Time, source *core.Service, port int32, serviceUID, installationUID types.UID, account string) (*Deployment, error) {
	return b.prepare(now, source, port, serviceUID, installationUID, account, false)
}

// Bootstrap is safe before the application and registry have been created.
// Scope the mount to the installation manager and the original Service.
func Bootstrap(source *core.Service, port, backend, listen int32, manager types.UID, account string) (*Deployment, error) {
	if source == nil || manager == "" {
		return nil, errors.New("missing bootstrap identity")
	}
	b := Binding{Installation: string(manager), Namespace: source.Namespace, Backend: backend, Listen: listen}
	return b.prepare(time.Time{}, source, port, source.UID, manager, account, true)
}

func (b Binding) prepare(now time.Time, source *core.Service, port int32, serviceUID, installationUID types.UID, account string, closed bool) (*Deployment, error) {
	if source == nil || serviceUID == "" || installationUID == "" || string(installationUID) != b.Installation || source.UID != serviceUID || source.Namespace != b.Namespace || source.DeletionTimestamp != nil || len(source.Spec.Selector) == 0 || source.Spec.Type != core.ServiceTypeClusterIP || source.Spec.ClusterIP == core.ClusterIPNone || source.Spec.PublishNotReadyAddresses || !label(account) || account == "default" {
		return nil, errors.New("unbound shared workload")
	}
	var target intstr.IntOrString
	for _, sp := range source.Spec.Ports {
		if sp.Protocol != core.ProtocolTCP || sp.Port != port {
			continue
		}
		if target != (intstr.IntOrString{}) {
			return nil, errors.New("ambiguous service port")
		}
		target = sp.TargetPort
		if target == (intstr.IntOrString{}) {
			target = intstr.FromInt32(sp.Port)
		}
	}
	if port < 1 || port > 65535 || target.Type == intstr.Int && target.IntVal != b.Backend || target.Type == intstr.String && target.StrVal == "" {
		return nil, errors.New("unbound service port")
	}
	var data []byte
	var err error
	if closed {
		data, err = b.closed()
	} else {
		data, err = b.Config(now)
	}
	if err != nil {
		return nil, err
	}
	bootstrap, listener, err := discovery(data)
	if err != nil {
		return nil, err
	}
	if len(bootstrap)+len(listener) > 900*1024 {
		return nil, errors.New("shared listener exceeds projection budget")
	}
	name := resourceName(installationUID, serviceUID, b.Backend, b.Listen)
	meta := metav1.ObjectMeta{Name: name, Namespace: b.Namespace}
	return &Deployment{
		Service: core.Service{ObjectMeta: meta, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: maps.Clone(source.Spec.Selector), Ports: []core.ServicePort{{Name: "http-user", Protocol: core.ProtocolTCP, Port: b.Listen, TargetPort: intstr.FromInt32(b.Listen)}}}},
		Config:  core.ConfigMap{ObjectMeta: meta, Data: map[string]string{"bootstrap.json": string(bootstrap), "listener.json": string(listener)}},
		account: account, listen: b.Listen, backend: b.Backend, target: target,
	}, nil
}

// Watch the directory, not a subPath mount: kubelet switches the ..data link
// when a new viewer snapshot or key set arrives.
func discovery(config []byte) ([]byte, []byte, error) {
	var doc struct {
		Static struct {
			Listeners []object `json:"listeners"`
			Clusters  []object `json:"clusters"`
		} `json:"static_resources"`
	}
	if err := json.Unmarshal(config, &doc); err != nil || len(doc.Static.Listeners) != 1 {
		return nil, nil, errors.New("invalid shared listener")
	}
	l := doc.Static.Listeners[0]
	l["@type"] = "type.googleapis.com/envoy.config.listener.v3.Listener"
	version := sha256.Sum256(config)
	if observerEnabled() {
		meta, _ := l["metadata"].(object)
		filters, _ := meta["filter_metadata"].(object)
		if filters == nil {
			return nil, nil, errProbe
		}
		filters["olares.receiver"] = object{"digest": fmt.Sprintf("%x", version)}
	}
	response, err := json.Marshal(object{"type_url": l["@type"], "version_info": fmt.Sprintf("%x", version), "resources": []object{l}})
	if err != nil {
		return nil, nil, err
	}
	src := object{"resource_api_version": "V3", "path_config_source": object{"path": mount + "/listener.json", "watched_directory": object{"path": mount}}}
	docBootstrap := object{"node": object{"id": "shared-user", "cluster": "shared-receiver"}, "static_resources": object{"clusters": doc.Static.Clusters}, "dynamic_resources": object{"lds_config": src}}
	if observerEnabled() {
		docBootstrap["admin"] = object{"address": object{"pipe": object{"path": adminPath}}}
	}
	bootstrap, err := json.Marshal(docBootstrap)
	return bootstrap, response, err
}

// A replaced listener must not retain old viewer bindings on pooled requests.
func envoyArgs(path string) []string {
	return []string{"-c", path, "--concurrency", "1", "--disable-hot-restart", "--log-level", "error", "--drain-time-s", "1", "--drain-strategy", "immediate"}
}

func (d *Deployment) sidecar() core.Container {
	return core.Container{
		Name: containerName, RestartPolicy: ptr.To(core.ContainerRestartPolicyAlways), Image: image, ImagePullPolicy: core.PullIfNotPresent,
		Args:                   envoyArgs(mount + "/bootstrap.json"),
		Ports:                  []core.ContainerPort{{Name: "http-user", Protocol: core.ProtocolTCP, ContainerPort: d.listen}},
		SecurityContext:        &core.SecurityContext{RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(65532)), RunAsGroup: ptr.To(int64(65532)), ReadOnlyRootFilesystem: ptr.To(true), AllowPrivilegeEscalation: ptr.To(false), Capabilities: &core.Capabilities{Drop: []core.Capability{"ALL"}}, SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault}},
		VolumeMounts:           []core.VolumeMount{{Name: containerName, MountPath: mount, ReadOnly: true}, {Name: maskName, MountPath: tokenPath, ReadOnly: true}},
		StartupProbe:           &core.Probe{ProbeHandler: core.ProbeHandler{TCPSocket: &core.TCPSocketAction{Port: intstr.FromInt32(d.listen)}}, PeriodSeconds: 2, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 30},
		ReadinessProbe:         &core.Probe{ProbeHandler: core.ProbeHandler{TCPSocket: &core.TCPSocketAction{Port: intstr.FromInt32(d.listen)}}, PeriodSeconds: 5, TimeoutSeconds: 1, SuccessThreshold: 1, FailureThreshold: 3},
		Resources:              core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("10m"), core.ResourceMemory: resource.MustParse("32Mi")}, Limits: core.ResourceList{core.ResourceMemory: resource.MustParse("96Mi")}},
		TerminationMessagePath: core.TerminationMessagePathDefault, TerminationMessagePolicy: core.TerminationMessageReadFile,
	}
}

// Inject operates on a controller-verified template before Pod creation.
// Neither a UUID annotation nor a matching container name proves injection.
func (d *Deployment) Inject(t *core.PodTemplateSpec) error {
	if !observerEnabled() || t == nil {
		return d.inject(t)
	}
	copy := t.DeepCopy()
	if err := d.inject(copy); err != nil {
		return err
	}
	t.Spec = copy.Spec
	return nil
}

func (d *Deployment) inject(t *core.PodTemplateSpec) error {
	invalid := errors.New("unsafe shared receiver template")
	if t == nil || d == nil || d.listen < 1024 || t.Spec.ServiceAccountName != d.account || t.Spec.HostNetwork || t.Spec.HostPID || t.Spec.HostIPC || ptr.Deref(t.Spec.ShareProcessNamespace, false) || len(t.Spec.EphemeralContainers) > 0 || len(t.Spec.Containers) == 0 {
		return invalid
	}
	for k, v := range d.Service.Spec.Selector {
		if value, ok := t.Labels[k]; !ok || v != value {
			return invalid
		}
	}
	if t.Annotations["linkerd.io/inject"] == "disabled" || t.Annotations["config.linkerd.io/proxy-enable-native-sidecar"] == "false" {
		return invalid
	}
	for _, key := range []string{"skip-inbound-ports", "skip-outbound-ports", "skip-subnets", "opaque-ports"} {
		if t.Annotations["config.linkerd.io/"+key] != "" {
			return invalid
		}
	}
	if d.target.Type == intstr.String {
		resolved, err := access.ContainerPort(t.Spec.Containers, d.target)
		if err != nil || resolved != d.backend {
			return invalid
		}
	}
	sidecar := d.sidecar()
	if observerEnabled() {
		if err := injectObserver(t, &sidecar, d.ObserverCA); err != nil {
			return err
		}
	}
	volume := core.Volume{Name: containerName, VolumeSource: core.VolumeSource{ConfigMap: &core.ConfigMapVolumeSource{LocalObjectReference: core.LocalObjectReference{Name: d.Config.Name}, DefaultMode: ptr.To(int32(0444))}}}
	// Occupy the standard token path only in the verifier. The application
	// keeps its own automount behavior and the verifier needs no API access.
	mask := core.Volume{Name: maskName, VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}
	hasContainer, hasVolume, hasMask := false, false, false
	for _, v := range t.Spec.Volumes {
		if obsolete(v.Name) {
			return invalid
		}
		if v.Name == maskName {
			if hasMask || !reflect.DeepEqual(v, mask) {
				return invalid
			}
			hasMask = true
		}
		if v.Name == containerName {
			if hasVolume || !reflect.DeepEqual(v, volume) {
				return invalid
			}
			hasVolume = true
		}
	}
	for index, group := range [][]core.Container{t.Spec.Containers, t.Spec.InitContainers} {
		for _, c := range group {
			if obsolete(c.Name) {
				return invalid
			}
			if c.Name == containerName {
				if index != 1 || hasContainer || !reflect.DeepEqual(c, sidecar) {
					return invalid
				}
				hasContainer = true
				continue
			}
			if c.SecurityContext != nil && ptr.Deref(c.SecurityContext.Privileged, false) {
				return invalid
			}
			for _, p := range c.Ports {
				if p.Name == "http-user" || p.ContainerPort == d.listen || p.HostPort != 0 {
					return invalid
				}
			}
			for _, v := range c.VolumeMounts {
				if v.Name == containerName || v.Name == maskName {
					return invalid
				}
			}
		}
	}
	if hasContainer != hasVolume || hasMask != (hasVolume && !observerEnabled()) {
		return invalid
	}
	if !hasContainer {
		t.Spec.InitContainers = append(t.Spec.InitContainers, sidecar)
		t.Spec.Volumes = append(t.Spec.Volumes, volume)
		if !observerEnabled() {
			t.Spec.Volumes = append(t.Spec.Volumes, mask)
		}
	}
	return nil
}

// MatchesPort distinguishes the original application port from the dedicated
// user listener after Kubernetes has resolved numeric and named target ports.
func (d *Deployment) MatchesPort(service string, port int32) bool {
	if service == d.Service.Name {
		return port == d.listen
	}
	return port == d.backend
}

func resourceName(manager, service types.UID, backend, listen int32) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%d", manager, service, backend, listen)))
	return fmt.Sprintf("shared-user-%x", digest[:12])
}

// Use the same mount after the application UID becomes available. The JWT
// audience remains scoped to the actual application UID inside the listener.
func (d *Deployment) BindManager(manager, service types.UID) error {
	if manager == "" || service == "" {
		return errors.New("missing receiver identity")
	}
	name := resourceName(manager, service, d.backend, d.listen)
	d.Service.Name, d.Config.Name = name, name
	return nil
}

func obsolete(name string) bool {
	switch name {
	case "mesh-out", "mesh-out-observer", "mesh-out-user", "mesh-out-user-token", "mesh-out-user-no-token", "mesh-out-user-admin":
		return true
	}
	return false
}
