package intranet

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestRegistryMDNSDomain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*unstructured.Unstructured)
		want   string
	}{
		{name: "registered user", want: "registry.alice.olares"},
		{name: "another registered user", change: func(user *unstructured.Unstructured) { user.SetName("bob") }, want: "registry.bob.olares"},
		{name: "initializing user", change: func(user *unstructured.Unstructured) { delete(user.Object, "status") }},
		{name: "guest", change: func(user *unstructured.Unstructured) {
			annotations := user.GetAnnotations()
			annotations["bytetrade.io/is-ephemeral"] = "true"
			user.SetAnnotations(annotations)
		}},
		{name: "deleted user", change: func(user *unstructured.Unstructured) {
			deleted := metav1.Now()
			user.SetDeletionTimestamp(&deleted)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &unstructured.Unstructured{Object: map[string]any{
				"status": map[string]any{"state": "Created"},
			}}
			user.SetName("alice")
			user.SetAnnotations(map[string]string{
				"bytetrade.io/zone": "alice.example.com",
			})
			if tc.change != nil {
				tc.change(user)
			}
			if got := registryMDNSDomain(user); got != tc.want {
				t.Fatalf("registry mDNS domain = %q, want %q", got, tc.want)
			}
		})
	}
}
