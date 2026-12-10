package webhook

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/apiserver/api"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	appfake "github.com/beclab/api/pkg/generated/clientset/versioned/fake"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func lookupNS(name string, labels map[string]string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func lookupAM(ns, app, owner string, typ v1alpha1.Type, created time.Time) *v1alpha1.ApplicationManager {
	return &v1alpha1.ApplicationManager{
		ObjectMeta: metav1.ObjectMeta{Name: ns + "-" + app, CreationTimestamp: metav1.NewTime(created)},
		Spec: v1alpha1.ApplicationManagerSpec{
			AppName: app, AppNamespace: ns, AppOwner: owner, Type: typ,
			Config: `{"appName":"` + app + `"}`,
		},
	}
}

type verbCounts struct{ list, get int }

func countAMVerbs(c *appfake.Clientset) *verbCounts {
	n := &verbCounts{}
	c.PrependReactor("*", "applicationmanagers", func(a k8stesting.Action) (bool, runtime.Object, error) {
		switch a.GetVerb() {
		case "list":
			n.list++
		case "get":
			n.get++
		}
		return false, nil, nil
	})
	return n
}

// A per-user, shared or middleware namespace resolves its
// ApplicationManager with a direct Get by name and never lists them all.
func TestGetAppConfigForNamespace_DirectGet(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		ns   *corev1.Namespace
		am   *v1alpha1.ApplicationManager
	}{
		{"per-user", lookupNS("librespeed-alice", map[string]string{nsOwnerLabel: "alice"}),
			lookupAM("librespeed-alice", "librespeed", "alice", v1alpha1.App, now)},
		{"shared", lookupNS("router-shared", map[string]string{nsOwnerLabel: "admin", "bytetrade.io/ns-shared": "true"}),
			lookupAM("router-shared", "router", "admin", v1alpha1.App, now)},
		{"middleware", lookupNS("pgapp-middleware", nil),
			lookupAM("pgapp-middleware", "pgapp", "alice", v1alpha1.Middleware, now)},
		{"owner with a dash in the app name", lookupNS("my-app-alice", map[string]string{nsOwnerLabel: "alice"}),
			lookupAM("my-app-alice", "my-app", "alice", v1alpha1.App, now)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A second, unrelated AM proves the answer is not "the only one".
			other := lookupAM("other-bob", "other", "bob", v1alpha1.App, now.Add(time.Minute))
			apps := appfake.NewSimpleClientset(tc.am, other)
			n := countAMVerbs(apps)
			kube := kubefake.NewSimpleClientset(tc.ns)

			am, cfg, _, _, err := GetAppConfigForNamespace(context.Background(), apps, kube, tc.ns.Name)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if am == nil || am.Name != tc.am.Name || cfg == nil {
				t.Fatalf("am = %v, want %s", am, tc.am.Name)
			}
			if n.list != 0 {
				t.Fatalf("LIST calls = %d, want 0", n.list)
			}
		})
	}
}

// Namespaces the name does not resolve still go through the full list,
// with the same answer as before.
func TestGetAppConfigForNamespace_FallsBackToList(t *testing.T) {
	now := time.Now()
	ns := lookupNS("user-space-alice", map[string]string{nsOwnerLabel: "alice"})
	am := lookupAM("user-space-alice", "olares-app", "alice", v1alpha1.App, now)
	apps := appfake.NewSimpleClientset(am)
	n := countAMVerbs(apps)
	kube := kubefake.NewSimpleClientset(ns)

	got, _, _, _, err := GetAppConfigForNamespace(context.Background(), apps, kube, ns.Name)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got == nil || got.Name != am.Name {
		t.Fatalf("am = %v, want %s", got, am.Name)
	}
	if n.list != 1 {
		t.Fatalf("LIST calls = %d, want 1", n.list)
	}
}

// A name that matches but points at another namespace is not taken; the
// list decides, and a namespace that belongs to no app is reported as
// such.
func TestGetAppConfigForNamespace_NoApp(t *testing.T) {
	ns := lookupNS("stray-alice", map[string]string{nsOwnerLabel: "alice"})
	wrong := lookupAM("elsewhere", "stray", "alice", v1alpha1.App, time.Now())
	wrong.Name = "stray-alice-stray"
	apps := appfake.NewSimpleClientset(wrong)
	kube := kubefake.NewSimpleClientset(ns)

	_, _, _, _, err := GetAppConfigForNamespace(context.Background(), apps, kube, ns.Name)
	if !errors.Is(err, api.ErrApplicationManagerNotFound) {
		t.Fatalf("err = %v, want ErrApplicationManagerNotFound", err)
	}
}

func TestCandidateAppNames(t *testing.T) {
	cases := []struct {
		ns   *corev1.Namespace
		want []string
	}{
		{lookupNS("user-space-alice", map[string]string{nsOwnerLabel: "alice"}), nil},
		{lookupNS("foo-alice", map[string]string{nsOwnerLabel: "alice"}), []string{"foo"}},
		{lookupNS("foo-shared", map[string]string{nsOwnerLabel: "admin"}), []string{"foo"}},
		{lookupNS("foo-middleware", nil), []string{"foo"}},
		{lookupNS("plain", nil), nil},
	}
	for _, tc := range cases {
		got := candidateAppNames(tc.ns)
		if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
			t.Errorf("candidateAppNames(%s) = %v, want %v", tc.ns.Name, got, tc.want)
		}
	}
}
