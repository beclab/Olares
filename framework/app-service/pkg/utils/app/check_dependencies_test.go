package app

import (
	"context"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestCheckDependenciesAcrossUsers(t *testing.T) {
	application := func(name, owner string, settings, labels map[string]string) *v1alpha1.Application {
		settings["version"] = "1.2.0"
		return &v1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-" + owner, Labels: labels},
			Spec:       v1alpha1.ApplicationSpec{Name: name, Owner: owner, Settings: settings},
		}
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		application("shared", "admin", map[string]string{"clusterScoped": "false"},
			map[string]string{constants.AppSharedLabel: constants.AppSharedTrue}),
		application("clusterscoped", "admin", map[string]string{"clusterScoped": "true"}, nil),
		application("private", "admin", map[string]string{"clusterScoped": "false"}, nil),
		application("own", "member", map[string]string{"clusterScoped": "false"}, nil),
	).Build()

	for _, tc := range []struct {
		name, dependency, version string
		optional, satisfied       bool
	}{
		{name: "shared app of another owner", dependency: "shared", version: ">=1.0.0", satisfied: true},
		{name: "shared app at a version outside the range", dependency: "shared", version: ">=2.0.0"},
		{name: "cluster-scoped app of another owner", dependency: "clusterscoped", version: ">=1.0.0", satisfied: true},
		{name: "another user's own app", dependency: "private", version: ">=1.0.0"},
		{name: "the user's own app", dependency: "own", version: ">=1.0.0", satisfied: true},
		{name: "not installed", dependency: "absent", version: ">=1.0.0"},
		{name: "optional and not installed", dependency: "absent", version: ">=1.0.0", optional: true, satisfied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := []appcfg.Dependency{{
				Name: tc.dependency, Version: tc.version, Type: constants.DependencyTypeApp, Mandatory: !tc.optional,
			}}
			unsatisfied, err := CheckDependencies(context.Background(), c, deps, "member", true)
			if satisfied := err == nil && len(unsatisfied) == 0; satisfied != tc.satisfied {
				t.Fatalf("satisfied = %t, want %t (unsatisfied %v, err %v)", satisfied, tc.satisfied, unsatisfied, err)
			}
		})
	}
}
