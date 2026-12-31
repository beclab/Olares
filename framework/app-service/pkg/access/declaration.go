package access

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

// WorkloadRef never supplies a namespace or UID. Both come from the verified scope.
type WorkloadRef struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Name       string           `json:"name,omitempty"`
	Selector   *ManagedSelector `json:"selector,omitempty"`
}

type ManagedSelector struct {
	MatchLabels map[string]string `json:"matchLabels"`
}

func (w WorkloadRef) Static() bool {
	return w.APIVersion == "apps/v1" && (w.Kind == "Deployment" || w.Kind == "StatefulSet" || w.Kind == "DaemonSet") &&
		w.Selector == nil && len(validation.IsDNS1123Subdomain(w.Name)) == 0
}

type TargetSpec struct {
	Namespace  string             `json:"namespace"`
	Service    string             `json:"service"`
	Account    string             `json:"serviceAccount"`
	PortName   string             `json:"portName"`
	Workload   *WorkloadRef       `json:"workloadRef,omitempty"`
	Port       int32              `json:"port,omitempty"`
	TargetPort intstr.IntOrString `json:"targetPort,omitempty"`
}

type SourceSpec struct {
	NamespaceType string       `json:"namespaceType,omitempty"`
	Namespace     string       `json:"namespace,omitempty"`
	Application   string       `json:"application"`
	Account       string       `json:"serviceAccount"`
	Workload      *WorkloadRef `json:"workloadRef,omitempty"`
}

func decodeSpec(o *unstructured.Unstructured, out any, path ...string) error {
	if o == nil {
		return fmt.Errorf("missing declaration")
	}
	raw, ok, err := unstructured.NestedFieldNoCopy(o.Object, path...)
	fields, valid := raw.(map[string]any)
	if err != nil || !ok || !valid {
		return fmt.Errorf("missing %s", strings.Join(path, "."))
	}
	for k, v := range fields {
		if v == nil {
			return fmt.Errorf("null %s", k)
		}
	}
	// Reject partial contracts before converting zero values or narrowing integers.
	if _, target := out.(*TargetSpec); target {
		_, work := fields["workloadRef"]
		port, hasPort := fields["port"]
		_, hasTarget := fields["targetPort"]
		if work != hasPort || work != hasTarget {
			return fmt.Errorf("partial target declaration")
		}
		if hasPort {
			n, ok := port.(int64)
			if !ok || n < 1 || n > 65535 {
				return fmt.Errorf("invalid service port")
			}
		}
	}
	return runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(fields, out, true)
}

func Target(set *unstructured.Unstructured) (TargetSpec, error) {
	var t TargetSpec
	if err := decodeSpec(set, &t, "spec", "target"); err != nil {
		return t, err
	}
	if Standalone(set) {
		t.Account = accountName(t.Namespace, t.Account)
	}
	if len(validation.IsDNS1123Label(t.Namespace)) != 0 || len(validation.IsDNS1035Label(t.Service)) != 0 || len(validation.IsDNS1123Label(t.PortName)) != 0 || len(validation.IsDNS1123Subdomain(t.Account)) != 0 || t.Account == "default" && (!Standalone(set) || t.Workload == nil || t.Workload.Kind != "Deployment" || !applicationAccount(t.Namespace, t.Workload.Name)) {
		return t, fmt.Errorf("invalid receiver identity")
	}
	if t.Workload != nil && (!t.Workload.Static() || !validPort(t.TargetPort)) {
		return t, fmt.Errorf("invalid receiver workload or port")
	}
	return t, nil
}

func validPort(p intstr.IntOrString) bool {
	if p.Type == intstr.String {
		return len(validation.IsValidPortName(p.StrVal)) == 0
	}
	return p.IntVal > 0 && p.IntVal <= 65535
}

// A named Service target is resolved once against the declaring template,
// then verified against each live Pod and EndpointSlice before authorization.
func ContainerPort(containers []core.Container, port intstr.IntOrString) (int32, error) {
	if !validPort(port) {
		return 0, fmt.Errorf("invalid target port")
	}
	var result int32
	for _, c := range containers {
		for _, p := range c.Ports {
			if p.Protocol != core.ProtocolTCP || (port.Type == intstr.String && p.Name != port.StrVal) || (port.Type == intstr.Int && p.ContainerPort != port.IntVal) {
				continue
			}
			if result != 0 || p.ContainerPort < 1 || p.ContainerPort > 65535 {
				return 0, fmt.Errorf("ambiguous container port")
			}
			result = p.ContainerPort
		}
	}
	if result == 0 {
		return 0, fmt.Errorf("undeclared TCP target port %s", port.String())
	}
	return result, nil
}

func SystemSource(p *unstructured.Unstructured) (SourceSpec, error) {
	var s SourceSpec
	if err := decodeSpec(p, &s, "spec", "system", "source"); err != nil {
		return s, err
	}
	if len(validation.IsDNS1123Subdomain(s.Application)) != 0 || len(validation.IsDNS1123Subdomain(s.Account)) != 0 || s.Account == "default" {
		return s, fmt.Errorf("invalid source identity")
	}
	switch s.NamespaceType {
	case "UserSpace":
		if _, present, _ := unstructured.NestedFieldNoCopy(p.Object, "spec", "system", "source", "namespace"); present || s.Workload != nil {
			return s, fmt.Errorf("user source must use its registered workload")
		}
	case "Platform":
		if !platformIdentity(s.Namespace, s.Application, s.Account) {
			return s, fmt.Errorf("invalid platform source")
		}
		if w := s.Workload; w != nil {
			if s.Namespace == "os-gateway" {
				if w.Name != "" || w.APIVersion != "apps/v1" || w.Kind != "Deployment" || w.Selector == nil || !maps.Equal(w.Selector.MatchLabels, gatewayLabels) {
					return s, fmt.Errorf("invalid gateway workload selector")
				}
			} else if !w.Static() || s.Namespace == "os-protected" && (w.Name != s.Application || w.Kind != "Deployment") {
				return s, fmt.Errorf("invalid source workload")
			}
		}
	default:
		return s, fmt.Errorf("unknown source type")
	}
	return s, nil
}

// Selector references have one canonical value for the verified gateway.
func (s SourceSpec) Key(namespace string) [6]string {
	k := [6]string{namespace, s.Application, s.Account, s.NamespaceType}
	if w := s.Workload; w != nil {
		k[4], k[5] = w.Kind, w.Name
	}
	return k
}

// New grants cannot silently downgrade to the pre-declaration resolver.
func declared(o *unstructured.Unstructured) bool {
	switch o.GetKind() {
	case setKind:
		target, err := Target(o)
		return err == nil && target.Workload != nil
	case policyKind:
		if stringAt(o, "spec", "requestRef") != "" {
			return true
		}
		source, err := SystemSource(o)
		return err == nil && (source.NamespaceType != "Platform" || source.Workload != nil)
	default:
		return true
	}
}

func opaquePort(ports string, n int32) bool {
	for _, part := range strings.Split(ports, ",") {
		if part == strconv.Itoa(int(n)) {
			return true
		}
	}
	return false
}
