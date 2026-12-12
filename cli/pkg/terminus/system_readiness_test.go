package terminus

import (
	"context"
	"testing"
	"time"

	"github.com/beclab/Olares/cli/pkg/systemcomponents"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestSystemReadinessPollRefreshesLinkerdDeployment(t *testing.T) {
	const namespace = "os-mesh"
	const name = "linkerd-identity"
	lists := 0
	kube := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithInterceptorFuncs(interceptor.Funcs{
		List: func(ctx context.Context, kube client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			deployments, ok := list.(*appsv1.DeploymentList)
			if !ok {
				return kube.List(ctx, list, opts...)
			}
			lists++
			deployment := appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Generation: 1},
				Status:     appsv1.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1},
			}
			if lists > 1 {
				deployment.Status.ReadyReplicas = 1
			}
			deployments.Items = []appsv1.Deployment{deployment}
			return nil
		},
	}).Build()
	check := CheckSystemComponentsReady{
		Components:   []systemcomponents.Component{{Namespace: namespace, Kind: systemcomponents.Deployment, Name: name}},
		WaitInterval: time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := check.check(ctx, kube); err != nil {
		t.Fatal(err)
	}
	if lists != 2 {
		t.Fatalf("got %d Deployment lists, want 2", lists)
	}
}
