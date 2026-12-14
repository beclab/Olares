package routecontrol

import (
	"testing"
	"time"

	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRouteObservationIsBoundToAuthorityAndExpires(t *testing.T) {
	source := &srr.SharedRouteRegistry{ObjectMeta: metav1.ObjectMeta{Namespace: "user-space-test", Name: "web", UID: "current-route", Generation: 3, Annotations: map[string]string{"gateway.olares.io/ext-auth-user": "test"}}}
	source.Status.Traffic = &srr.RouteTrafficObservation{Binding: routeBinding(source), CheckedAt: metav1.Now(), Backends: true, Receivers: true, Serving: true}
	reader := SharedRouteReconciler{}
	if !reader.observation(t.Context(), nil, GatewayRef{}, source).Serving {
		t.Fatal("fresh controller evidence did not admit current route")
	}
	for name, change := range map[string]func(*srr.SharedRouteRegistry){
		"new route":          func(r *srr.SharedRouteRegistry) { r.UID = "new-route" },
		"new generation":     func(r *srr.SharedRouteRegistry) { r.Generation++ },
		"authority metadata": func(r *srr.SharedRouteRegistry) { r.Annotations["gateway.olares.io/ext-auth-user"] = "another" },
		"different owner":    func(r *srr.SharedRouteRegistry) { r.OwnerReferences = []metav1.OwnerReference{{UID: "new-owner"}} },
		"expired evidence": func(r *srr.SharedRouteRegistry) {
			r.Status.Traffic.CheckedAt = metav1.NewTime(time.Now().Add(-3 * routeRefresh))
		},
		"future evidence": func(r *srr.SharedRouteRegistry) {
			r.Status.Traffic.CheckedAt = metav1.NewTime(time.Now().Add(time.Minute))
		},
		"missing evidence": func(r *srr.SharedRouteRegistry) { r.Status.Traffic = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := source.DeepCopy()
			change(r)
			got := reader.observation(t.Context(), nil, GatewayRef{}, r)
			if got.Serving || got.Receivers || got.Backends {
				t.Fatal("stale evidence admitted a route")
			}
		})
	}
}

func TestTrafficReceiptCannotCrossSelection(t *testing.T) {
	route := &srr.SharedRouteRegistry{ObjectMeta: metav1.ObjectMeta{Name: "desktop", Namespace: "user-space-test", UID: "one", Generation: 1}}
	if routeReceipt(route, "revision-a") == routeReceipt(route, "revision-b") || routeReceipt(route, "revision-a") == routeBinding(route) {
		t.Fatal("route observation survived a change to the selected policy")
	}
}
