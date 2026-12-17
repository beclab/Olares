package network

import (
	"context"
	"fmt"
	"maps"
	"strconv"

	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

var endpointSlices = discovery.SchemeGroupVersion.WithResource("endpointslices")

func validJWKSPort(port int32) bool {
	return port > 0 && port <= 65535 && port != 6755 && port != 4143
}

// The image's default port is needed before app-service exists. A non-default
// listener must agree with the issuer's Service and its resolved named port.
// A stale slice from an earlier Service cannot authorize a new port.
func (e *executor) jwksPort(ctx context.Context) (int32, error) {
	const ns = "os-framework"
	svc, err := e.kube.CoreV1().Services(ns).Get(ctx, "caller-jwt-jwks", meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return e.JWKS, nil
	}
	if err != nil {
		return 0, err
	}
	if svc.UID == "" || svc.DeletionTimestamp != nil || svc.Spec.Type == core.ServiceTypeExternalName ||
		svc.Labels[ManagedBy] != "app-service" || !maps.Equal(svc.Spec.Selector, map[string]string{"tier": "app-service"}) || len(svc.Spec.Ports) != 1 {
		return 0, fmt.Errorf("unexpected JWKS service")
	}
	p := svc.Spec.Ports[0]
	if p.Name != "https" || p.Protocol != core.ProtocolTCP || p.Port != 443 || p.TargetPort != intstr.FromString("jwks") {
		return 0, fmt.Errorf("unexpected JWKS target")
	}
	raw := svc.Annotations["gateway.olares.io/jwks-listen-port"]
	port := e.JWKS
	if raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || !validJWKSPort(int32(n)) {
			return 0, fmt.Errorf("invalid JWKS listener")
		}
		port = int32(n)
	}
	list, err := e.kube.DiscoveryV1().EndpointSlices(ns).List(ctx, meta.ListOptions{LabelSelector: discovery.LabelServiceName + "=" + svc.Name})
	if err != nil {
		return 0, err
	}
	if list.Continue != "" || list.ResourceVersion == "" {
		return 0, fmt.Errorf("incomplete JWKS endpoint list")
	}
	return verifiedPort(svc, list.Items, port, e.JWKS)
}

func verifiedPort(svc *core.Service, slices []discovery.EndpointSlice, port, bootstrap int32) (int32, error) {
	matched := false
	for i := range slices {
		s := &slices[i]
		if s.DeletionTimestamp != nil || !meta.IsControlledBy(s, svc) || s.Labels[discovery.LabelManagedBy] != "endpointslice-controller.k8s.io" {
			continue
		}
		for _, ep := range s.Endpoints {
			if ep.Conditions.Ready != nil && !*ep.Conditions.Ready {
				continue
			}
			ref := ep.TargetRef
			if ref == nil || ref.Kind != "Pod" || ref.Namespace != svc.Namespace || ref.UID == "" {
				return 0, fmt.Errorf("invalid JWKS endpoint")
			}
			if len(s.Ports) != 1 {
				return 0, fmt.Errorf("ambiguous JWKS endpoint ports")
			}
			p := s.Ports[0]
			if p.Name == nil || *p.Name != "https" || p.Port == nil || *p.Port != port || p.Protocol == nil || *p.Protocol != core.ProtocolTCP {
				return 0, fmt.Errorf("JWKS listener and endpoints disagree")
			}
			matched = true
		}
	}
	if !matched && port != bootstrap {
		return 0, fmt.Errorf("waiting for JWKS listener")
	}
	return port, nil
}
