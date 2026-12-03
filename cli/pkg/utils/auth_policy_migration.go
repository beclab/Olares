package utils

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/storage/driver"
	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
)

// MigrateAuthBackend waits for in-place ownership transfer before Helm drops the
// old objects from its manifest. Fresh installs have no strict Auth enrollment.
func MigrateAuthBackend(ctx context.Context, config *rest.Config, cfg *action.Configuration, chartDir string) error {
	// A bundle with the old policy template still expects Helm to own these objects.
	_, err := os.Stat(filepath.Join(chartDir, "templates", "deploy", "auth_backend_http_mesh.yaml"))
	if err == nil {
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	prev, err := cfg.Releases.Deployed(frameworkRelease)
	if errors.Is(err, driver.ErrNoDeployedReleases) || errors.Is(err, driver.ErrReleaseNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var oldChart bool
	for _, f := range prev.Chart.Templates {
		if filepath.Base(f.Name) == "auth_backend_http_mesh.yaml" {
			oldChart = true
			break
		}
	}
	if !oldChart {
		return nil
	}
	payload, err := json.Marshal(prev.Config["authBackendHTTPMesh"])
	if err != nil {
		return err
	}
	var stored frameworkmesh.LegacyAuth
	if err := json.Unmarshal(payload, &stored); err != nil {
		return err
	}
	desired, err := stored.Objects()
	if err != nil {
		return err
	}
	kube, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	// Detect a live strict workload even when release history has lost its
	// enrollment. Withhold the chart update instead of downgrading the listener.
	deployment, err := kube.AppsV1().Deployments(frameworkRelease).Get(ctx, "authelia-backend", meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if !stored.Enforce {
		if err == nil && deployment.Spec.Template.Labels["traffic.olares.io/auth-backend-http"] == "strict" {
			return fmt.Errorf("strict Auth deployment lacks its release enrollment")
		}
		return nil
	}
	if err != nil || deployment.Spec.Template.Labels["traffic.olares.io/auth-backend-http"] != "strict" || deployment.Spec.Template.Annotations["config.linkerd.io/default-inbound-policy"] != "deny" {
		return fmt.Errorf("cannot confirm the deployed strict Auth listener")
	}
	dc, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	return handoffAuthPolicies(ctx, kube, dc, stored, desired)
}

func handoffAuthPolicies(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, stored frameworkmesh.LegacyAuth, desired []unstructured.Unstructured) error {
	labels := map[string]string{catalog.OwnerLabel: catalog.Owner}
	cms := kube.CoreV1().ConfigMaps(frameworkRelease)
	encoded, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	cm, err := cms.Get(ctx, frameworkmesh.AuthEnrollmentName, meta.GetOptions{})
	if !apierrors.IsNotFound(err) && err != nil {
		return err
	}
	if err == nil {
		if cm.Immutable == nil || !*cm.Immutable || cm.Labels[catalog.OwnerLabel] != catalog.Owner || cm.DeletionTimestamp != nil || cm.Data["enrollment"] != string(encoded) {
			return fmt.Errorf("Auth enrollment changed during migration")
		}
	} else {
		// A stale or locally narrowed live grant must never be broadened by the import.
		for i := range desired {
			obj := &desired[i]
			gvr, err := frameworkmesh.Resource(obj.GetKind())
			if err != nil {
				return err
			}
			live, err := dc.Resource(gvr).Namespace(frameworkRelease).Get(ctx, obj.GetName(), meta.GetOptions{})
			if err != nil {
				return err
			}
			if live.GetDeletionTimestamp() != nil || len(live.GetOwnerReferences()) != 0 || live.GetLabels()[catalog.OwnerLabel] != "Helm" ||
				live.GetAnnotations()["meta.helm.sh/release-name"] != frameworkRelease || live.GetAnnotations()["meta.helm.sh/release-namespace"] != frameworkRelease ||
				!reflect.DeepEqual(live.Object["spec"], obj.Object["spec"]) {
				return fmt.Errorf("unexpected Auth policy owner or spec for %s %s", obj.GetKind(), obj.GetName())
			}
		}
	}
	if err := ensureAuthPolicyRBAC(ctx, kube, desired); err != nil {
		return err
	}
	if cm == nil || cm.Name == "" {
		_, err = cms.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: frameworkmesh.AuthEnrollmentName, Namespace: frameworkRelease, Labels: labels}, Immutable: ptr.To(true), Data: map[string]string{"enrollment": string(encoded)}}, meta.CreateOptions{})
		if err != nil {
			return err
		}
	}
	return wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		for i := range desired {
			obj := &desired[i]
			gvr, err := frameworkmesh.Resource(obj.GetKind())
			if err != nil {
				return false, err
			}
			live, err := dc.Resource(gvr).Namespace(frameworkRelease).Get(ctx, obj.GetName(), meta.GetOptions{})
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if live.GetDeletionTimestamp() != nil || live.GetLabels()[catalog.OwnerLabel] != catalog.Owner || live.GetLabels()[frameworkmesh.MigratedLabel] != "auth-backend" ||
				live.GetAnnotations()["helm.sh/resource-policy"] != "keep" || !reflect.DeepEqual(obj.Object["spec"], live.Object["spec"]) {
				return false, nil
			}
		}
		return true, nil
	})
}

func ensureAuthPolicyRBAC(ctx context.Context, kube kubernetes.Interface, desired []unstructured.Unstructured) error {
	metadata := meta.ObjectMeta{Name: frameworkmesh.EnrollmentRole, Namespace: frameworkRelease, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}
	rules := []rbac.PolicyRule{}
	for _, kind := range []string{"Server", "HTTPRoute", "MeshTLSAuthentication", "AuthorizationPolicy"} {
		resource, err := frameworkmesh.Resource(kind)
		if err != nil {
			return err
		}
		var names []string
		for i := range desired {
			if desired[i].GetKind() == kind {
				names = append(names, desired[i].GetName())
			}
		}
		if len(names) == 0 {
			continue
		}
		rules = append(rules, rbac.PolicyRule{APIGroups: []string{resource.Group}, Resources: []string{resource.Resource}, ResourceNames: names, Verbs: []string{"get", "update"}},
			rbac.PolicyRule{APIGroups: []string{resource.Group}, Resources: []string{resource.Resource}, Verbs: []string{"create"}})
	}
	return ensureEnrollmentRole(ctx, kube, metadata, rules)
}
