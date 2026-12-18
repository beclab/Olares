package zotregistry

import (
	"reflect"
	"testing"

	"github.com/beclab/Olares/daemon/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestDesiredRegistryConfiguration(t *testing.T) {
	user := func(name, zone, state, ephemeral string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"state": state}}}
		u.SetName(name)
		u.SetAnnotations(map[string]string{"bytetrade.io/zone": zone, "bytetrade.io/is-ephemeral": ephemeral})
		return u
	}
	state := &utils.ZotRegistryState{
		Users: []*unstructured.Unstructured{
			user("alice", "Alice.Custom.Example.", "Created", ""),
			user("bob", "bob.olares.example", "Created", ""),
			user("pending", "", "Created", ""),
			user("deleting", "deleting.olares.example", "Deleting", ""),
			user("ephemeral", "ephemeral.olares.example", "Created", "true"),
		},
		Service: &corev1.Service{Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP, ClusterIP: "fd00::10",
			Ports: []corev1.ServicePort{{Name: "token", Port: 8080}, {Name: "registry", Port: 5000}},
		}},
		Secret: &corev1.Secret{Data: map[string][]byte{"password": []byte("node-password")}},
	}
	hosts, endpoint, password, err := desiredConfig(state)
	want := []string{"registry.alice.custom.example", "registry.alice.olares.local", "registry.bob.olares.example", "registry.bob.olares.local"}
	if err != nil || !reflect.DeepEqual(hosts, want) || endpoint != "[fd00::10]:5000" || string(password) != "node-password" {
		t.Fatalf("unexpected zot desired state: hosts=%v endpoint=%s err=%v", hosts, endpoint, err)
	}
	state.Secret = nil
	hosts, endpoint, password, err = desiredConfig(state)
	if err != nil || len(hosts) != 0 || endpoint != "" || password != nil {
		t.Fatal("a deleted Secret must clear the desired state")
	}
}
