package routecontrol

import (
	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srr "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"testing"
)

func TestBoundApplicationEntry(t *testing.T) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{app.AddToScheme, core.AddToScheme, apps.AddToScheme, srr.AddToScheme} {
		require.NoError(t, add(scheme))
	}
	const ns = "notes-alice"
	a := &app.Application{ObjectMeta: meta.ObjectMeta{Name: app.AppResourceName("notes", ns), UID: "installed", Annotations: map[string]string{access.WorkloadKey: "work", access.AccountKey: "identity", access.AccountNameKey: "notes-sa"}}}
	a.Spec.Namespace, a.Spec.Name, a.Spec.Appid, a.Spec.Owner, a.Spec.DeploymentName = ns, "notes", "notes01", "alice", "notes"
	a.Spec.Entrances = []app.Entrance{{Name: "web", Host: "notes", Port: 80}}
	a.Spec.Settings = map[string]string{"customDomain": "{\"web\":{\"third_level_domain\":\"pad\"}}"}
	hosts, err := gateway.ApplicationAuthorities(a, 0, "alice.example.org")
	require.NoError(t, err)
	require.Contains(t, hosts, "pad.alice.example.org")
	require.Contains(t, hosts, "pad.alice.olares.local")
	for _, h := range hosts {
		require.NotContains(t, h, "*")
	}
	sa := &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "notes-sa", Namespace: ns, UID: "identity"}}
	d := &apps.Deployment{ObjectMeta: meta.ObjectMeta{Name: "notes", Namespace: ns, UID: "work"}}
	labels := map[string]string{"app": "notes"}
	d.Spec.Selector = &meta.LabelSelector{MatchLabels: labels}
	d.Spec.Template.Labels = labels
	d.Spec.Template.Annotations = map[string]string{"linkerd.io/inject": "enabled"}
	d.Spec.Template.Spec.ServiceAccountName = sa.Name
	svc := &core.Service{ObjectMeta: meta.ObjectMeta{Name: "notes", Namespace: ns, UID: "service"}, Spec: core.ServiceSpec{Type: core.ServiceTypeClusterIP, Selector: labels, Ports: []core.ServicePort{{Port: 80, Protocol: core.ProtocolTCP}}}}
	r := &srr.SharedRouteRegistry{ObjectMeta: meta.ObjectMeta{Name: gateway.ResourceNameForEntranceApp(a.Spec.Appid, "web"), Namespace: ns, Labels: map[string]string{"app.kubernetes.io/managed-by": "app-service"}, OwnerReferences: []meta.OwnerReference{{Kind: "Application", Name: a.Name, UID: a.UID, APIVersion: app.GroupVersion.String(), Controller: ptr.To(true)}}}}
	r.Spec.HostPatterns = hosts
	r.Spec.Upstream = srr.UpstreamRef{ServiceName: svc.Name, Port: 80}
	owner := EntryBinding{Owner: "alice", Zone: "alice.example.org"}
	check := func(ok bool) {
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(a, sa, d, svc).Build()
		id, err := routeReceiver(t.Context(), c, r, owner)
		if ok {
			require.NoError(t, err)
			require.Equal(t, svc.UID, id)
		} else {
			require.Error(t, err)
		}
	}
	check(true)
	r.Spec.HostPatterns = []string{"pad.bob.example.org"}
	check(false)
	r.Spec.HostPatterns = hosts
	sa.UID = "replaced"
	check(false)
	sa.UID = "identity"
	r.OwnerReferences[0].UID = "forged"
	check(false)
	r.OwnerReferences[0].UID = a.UID
	check(true)
	a.Spec.Settings["customDomain"] = "{\"web\":{\"third_party_domain\":\"other.example.org\"}}"
	_, err = gateway.ApplicationAuthorities(a, 0, owner.Zone)
	require.Error(t, err)
}
