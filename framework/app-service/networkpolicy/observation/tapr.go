package observation

import (
	"context"
	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func TAPRRoutes(retired bool) []launcher.Route {
	routes := []launcher.Route{{Namespace: "os-platform", Name: "tapr-request-info", Server: "tapr-http", Authorization: "tapr-request-info"}}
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
	policy, err := client.NetworkingV1().NetworkPolicies(want.Namespace).Get(ctx, catalog.Prefix+want.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return policy.DeletionTimestamp == nil && policy.Labels[catalog.OwnerLabel] == catalog.Owner && equality.Semantic.DeepEqual(policy.Spec, want.Spec), nil
}
