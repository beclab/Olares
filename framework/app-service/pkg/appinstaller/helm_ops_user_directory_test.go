package appinstaller

import (
	"errors"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestUserDirectoryBindingLifecycle(t *testing.T) {
	ctx := t.Context()
	const namespace, app, name = "notes-alice", "notes", "notes-alice:lldap-provider"
	kube := fake.NewSimpleClientset()
	bindings := kube.RbacV1().ClusterRoleBindings()
	for _, account := range []string{"default", "notes-runtime"} {
		if err := reconcileUserDirectoryBinding(ctx, kube, namespace, app, account, true); err != nil {
			t.Fatal(err)
		}
		binding, err := bindings.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if binding.RoleRef.Name != userDirectoryRole || len(binding.Subjects) != 1 ||
			binding.Subjects[0] != (rbacv1.Subject{Kind: "ServiceAccount", Name: account, Namespace: namespace}) {
			t.Fatalf("unexpected directory binding: %+v", binding)
		}
	}
	if err := reconcileUserDirectoryBinding(ctx, kube, namespace, app, "default", false); err != nil {
		t.Fatal(err)
	}
	if _, err := bindings.Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("platform binding remains after removal: %v", err)
	}
	legacy := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if _, err := bindings.Create(ctx, legacy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := reconcileUserDirectoryBinding(ctx, kube, namespace, app, "default", false); err != nil {
		t.Fatal(err)
	}
	if _, err := bindings.Get(ctx, name, metav1.GetOptions{}); err != nil {
		t.Fatalf("legacy binding was removed: %v", err)
	}
}

func TestUpgradeWithPermanentUserDirectoryBinding(t *testing.T) {
	ctx := t.Context()
	const namespace, name, legacyName = "notes-alice", "notes-alice:lldap-provider", "notes-alice-legacy:lldap"
	legacy := &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: legacyName, Annotations: map[string]string{"meta.helm.sh/release-name": "notes"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: userDirectoryRole},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: namespace, Name: "default"}},
	}
	kube := fake.NewSimpleClientset(legacy)
	bindings := kube.RbacV1().ClusterRoleBindings()
	h := &HelmOps{ctx: ctx, app: &appcfg.ApplicationConfig{Namespace: namespace, AppName: "notes", UserDirectory: true}}
	if err := h.upgradeWithUserDirectoryPermission(kube, func() error {
		binding, err := bindings.Get(ctx, name, metav1.GetOptions{})
		if err != nil || binding.RoleRef != legacy.RoleRef || len(binding.Subjects) != 1 || binding.Subjects[0] != legacy.Subjects[0] {
			t.Fatalf("formal binding missing or incorrect before Helm: %v, %v", binding, err)
		}
		return bindings.Delete(ctx, legacyName, metav1.DeleteOptions{})
	}); err != nil {
		t.Fatal(err)
	}
	remaining, err := bindings.List(ctx, metav1.ListOptions{})
	if err != nil || len(remaining.Items) != 1 || remaining.Items[0].Name != name {
		t.Fatalf("expected only the formal binding after Helm: %v, %v", remaining, err)
	}

	if err := reconcileUserDirectoryBinding(ctx, kube, "notes-bob", "notes", "default", true); err != nil {
		t.Fatal(err)
	}
	if _, err := bindings.Get(ctx, "notes-bob:lldap-provider", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	shadow := legacy.DeepCopy()
	shadow.Name = name
	if err := bindings.Delete(ctx, name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := bindings.Create(ctx, shadow, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := h.upgradeWithUserDirectoryPermission(kube, func() error {
		t.Fatal("Helm upgrade ran with a name already owned by the chart")
		return nil
	}); err == nil {
		t.Fatal("expected a binding name collision")
	}
}

func TestFailedUpgradeKeepsUserDirectoryBinding(t *testing.T) {
	const namespace, name, legacyName = "notes-alice", "notes-alice:lldap-provider", "notes-legacy:lldap"
	for _, previous := range []string{"", "default"} {
		t.Run("previous="+previous, func(t *testing.T) {
			ctx := t.Context()
			kube := fake.NewSimpleClientset(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: legacyName}})
			bindings := kube.RbacV1().ClusterRoleBindings()
			if previous != "" {
				if err := reconcileUserDirectoryBinding(ctx, kube, namespace, "notes", previous, true); err != nil {
					t.Fatal(err)
				}
			}
			account := "notes-runtime"
			h := &HelmOps{ctx: ctx, app: &appcfg.ApplicationConfig{
				Namespace: namespace, AppName: "notes", ServiceAccountName: &account, UserDirectory: true,
			}}
			helmErr := errors.New("Helm upgrade failed")
			err := h.upgradeWithUserDirectoryPermission(kube, func() error {
				if err := bindings.Delete(ctx, legacyName, metav1.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
				return helmErr
			})
			if !errors.Is(err, helmErr) {
				t.Fatalf("expected Helm upgrade error, got %v", err)
			}
			binding, err := bindings.Get(ctx, name, metav1.GetOptions{})
			if err != nil || len(binding.Subjects) != 1 || binding.Subjects[0].Name != account {
				t.Fatalf("unexpected binding after failed upgrade: %v, %v", binding, err)
			}
		})
	}
}
