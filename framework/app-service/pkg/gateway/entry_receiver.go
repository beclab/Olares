package gateway

import (
	"context"
	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"maps"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"slices"
)

// EntryReceiver observes Pod ports only for Services with a named TCP target.
// Numeric targets are available during cold start, before any Pod is scheduled.
func EntryReceiver(ctx context.Context, r client.Reader, svc *core.Service, port int32) (*netv1.NetworkPolicy, error) {
	var pods core.PodList
	named := slices.ContainsFunc(svc.Spec.Ports, func(p core.ServicePort) bool {
		return p.Port == port && (p.Protocol == "" || p.Protocol == core.ProtocolTCP) && p.TargetPort.Type == intstr.String
	})
	if named && len(svc.Spec.Selector) > 0 {
		selector := maps.Clone(svc.Spec.Selector)
		selector["linkerd.io/control-plane-ns"] = "os-mesh"
		if err := r.List(ctx, &pods, client.InNamespace(svc.Namespace), client.MatchingLabels(selector)); err != nil {
			return nil, err
		}
	}
	return catalog.GatewayReceiver(svc, port, pods.Items...), nil
}
