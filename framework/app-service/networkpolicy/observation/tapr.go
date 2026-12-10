package observation

import (
	"context"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func TAPRRoutes(retired bool) []launcher.Route {
	var routes []launcher.Route
	for _, c := range rules.ProtectedCalls("tapr-http") {
		routes = append(routes, launcher.Route{Namespace: "os-platform", Name: c.Name, Server: c.Listener, Authorization: c.Name})
	}
	if !retired {
		routes = append(routes, launcher.Route{Namespace: "os-platform", Name: "tapr-control-hub", Server: "tapr-http", Authorization: "tapr-control-hub"})
	}
	return routes
}

func TAPRReceiver(ctx context.Context, client kubernetes.Interface, retired bool) (bool, error) {
	want := catalog.TAPRIngress()
	if retired {
		catalog.WithdrawTenantProxy(want)
	}
	for _, p := range []*netv1.NetworkPolicy{want, catalog.ProtectedIngress("tapr-http", "os-platform", rules.ProtectedCalls("tapr-http"))} {
		if p == nil {
			continue
		}
		ready, err := verifiedIngress(ctx, client, p)
		if !ready || err != nil {
			return ready, err
		}
	}
	return true, nil
}

func JWKSIngressReady(ctx context.Context, kube kubernetes.Interface) (bool, error) {
	want := catalog.JWKSIngress()
	want.Name = strings.TrimPrefix(want.Name, catalog.Prefix)
	return verifiedIngress(ctx, kube, want)
}
func verifiedIngress(ctx context.Context, client kubernetes.Interface, p *netv1.NetworkPolicy) (bool, error) {
	policy, err := client.NetworkingV1().NetworkPolicies(p.Namespace).Get(ctx, catalog.Prefix+p.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if policy.DeletionTimestamp != nil || policy.Labels[catalog.OwnerLabel] != catalog.Owner || !equality.Semantic.DeepEqual(policy.Spec, p.Spec) {
		return false, nil
	}
	return true, nil
}
