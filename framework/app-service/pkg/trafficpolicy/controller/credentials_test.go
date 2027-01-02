package controller

import (
	"encoding/json"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	"github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/network"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestOnlyCredentialRequestersReachProtectedReceiver(t *testing.T) {
	const pin = types.UID("installation")
	sc := runtime.NewScheme()
	require.NoError(t, scheme.AddToScheme(sc))
	require.NoError(t, app.AddToScheme(sc))
	var objects []client.Object
	c := &Controller{Installation: pin}
	add := func(name, space string, shared bool, credentials *app.CredentialAccess) {
		ns := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: space, UID: types.UID(space), Annotations: map[string]string{Installation: string(pin)}, Labels: map[string]string{
			network.ScopeLabel: space, security.NamespaceOwnerLabel: "alice", constants.ApplicationNameLabel: name,
		}}}
		if shared {
			ns.Labels[constants.AppSharedLabel] = constants.AppSharedTrue
		}
		id := types.UID("manager-" + name)
		inventory, err := json.Marshal(Inventory{UID: ns.UID, Owner: "alice", State: network.Complete, Workload: id})
		require.NoError(t, err)
		record := &core.ConfigMap{ObjectMeta: meta.ObjectMeta{
			Name: prefix + space, Namespace: Control, UID: types.UID("record-" + name),
			Annotations: map[string]string{Installation: string(pin)}, Labels: map[string]string{workloadKey: string(id)},
			OwnerReferences: []meta.OwnerReference{{APIVersion: "v1", Kind: "Namespace", Name: space, UID: ns.UID}},
		}, Data: map[string]string{"inventory": string(inventory)}}
		a := &app.Application{ObjectMeta: meta.ObjectMeta{Name: app.AppResourceName(name, space)}}
		a.Spec.Name, a.Spec.Namespace, a.Spec.Owner, a.Spec.Credentials = name, space, "alice", credentials
		objects = append(objects, ns, record, a)
		c.status.verified.Store(space, workloadPin{ns.UID, id})
	}
	access := func(owner string) *app.CredentialAccess {
		return &app.CredentialAccess{ServiceAccount: "main", Owner: owner, Requests: []app.CredentialRequest{{Name: "video", Kind: "cookie"}}}
	}
	add("player", "player-alice", false, access("alice"))
	add("reader", "reader-shared", true, access("alice"))
	add("plain", "plain-alice", false, nil)
	add("empty", "empty-alice", false, &app.CredentialAccess{ServiceAccount: "main", Owner: "alice"})
	add("foreign", "foreign-alice", false, access("bob"))
	store := fake.NewClientBuilder().WithScheme(sc).WithObjects(objects...).Build()
	c.Client, c.reader = store, store

	var inv Inventory
	require.NoError(t, c.runtimeSources(t.Context(), &inv, "os-protected"))
	require.ElementsMatch(t, []Source{
		{"player-alice", "alice", "player-alice", []string{"integration-app"}},
		{"reader-shared", "alice", "reader-shared", []string{"integration-shared"}},
	}, inv.Dependencies)

	inv = Inventory{}
	require.NoError(t, c.runtimeSources(t.Context(), &inv, "os-network"))
	require.Empty(t, inv.Dependencies)
}
