package access

import (
	"encoding/json"
	"strconv"
	"strings"

	core "k8s.io/api/core/v1"
)

const (
	DirectKey   = Group + "/direct-inbound"
	DirectLabel = Group + "/direct-port-"
	inboundKey  = "config.linkerd.io/skip-inbound-ports"
)

// DirectPorts describes the registered template, not a grant. Names are
// resolved on the workload so the network writer needs no cluster-wide Pod read.
type DirectPorts struct {
	Skip  string           `json:"skip"`
	Names map[string]int32 `json:"names,omitempty"`
}

func validApplicationPort(port int32) bool {
	return port > 0 && port <= 65535 && port != 4140 && port != 4143 && port != 4190 && port != 4191
}

func (d DirectPorts) Includes(port int32) bool {
	return validApplicationPort(port) && strings.Contains(","+d.Skip+",", ","+strconv.Itoa(int(port))+",")
}

func (d DirectPorts) Named(name string, protocol core.Protocol) int32 {
	return d.Names[string(protocol)+"/"+name]
}

func RecordDirectPorts(out map[string]string, t *core.PodTemplateSpec) {
	delete(out, DirectKey)
	d := DirectPorts{Skip: t.Annotations[inboundKey], Names: map[string]int32{}}
	if d.Skip == "" || t.Spec.HostNetwork || !applicationPorts(&core.Pod{ObjectMeta: t.ObjectMeta}, 0, 0, 0) {
		return
	}
	for _, c := range t.Spec.Containers {
		for _, p := range c.Ports {
			if p.Name == "" {
				continue
			}
			protocol := p.Protocol
			if protocol == "" {
				protocol = core.ProtocolTCP
			}
			key := string(protocol) + "/" + p.Name
			if _, exists := d.Names[key]; exists {
				return
			}
			d.Names[key] = p.ContainerPort
		}
	}
	b, _ := json.Marshal(d)
	out[DirectKey] = string(b)
}

// A selector cannot match annotations. Label only the opted-in ports of
// each new Pod, so a rolling replica without the exception stays isolated.
func LabelDirectPorts(p *core.Pod) bool {
	raw := p.Annotations[inboundKey]
	if raw == "" || !applicationPorts(p, 0, 0, 0) {
		return false
	}
	if p.Labels == nil {
		p.Labels = make(map[string]string)
	}
	for item := range strings.SplitSeq(raw, ",") {
		p.Labels[DirectLabel+item] = "true"
	}
	return true
}
