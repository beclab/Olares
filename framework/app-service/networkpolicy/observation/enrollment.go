package observation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

// InventoryDigest binds a rollout check to the exact tenant/phase inventory
// the installer reviewed. The controller reads the trusted record independently.
func InventoryDigest(f fm.Framework) string {
	b, _ := json.Marshal(f)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

var frameworkChecks = []string{"framework-owned", "framework-api", "market-api", "market-receiver"}

func enrollmentReady(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, check, scope string) (bool, error) {
	if check == "market-lifecycle" {
		pending, err := MarketLifecycle(ctx, dc)
		return pending == "", err
	}
	ns, record := fm.Namespace, fm.FrameworkRecord
	if check == "platform-owned" {
		ns, record = "os-platform", fm.PlatformRecord
	}
	cm, err := kube.CoreV1().ConfigMaps(ns).Get(ctx, record, meta.GetOptions{})
	if err != nil {
		return false, err
	}
	if cm.DeletionTimestamp != nil || len(cm.OwnerReferences) != 0 || cm.Labels[catalog.OwnerLabel] != catalog.Owner || cm.Annotations["meta.helm.sh/release-name"] != "" {
		return false, fmt.Errorf("unexpected policy inventory owner in %s", ns)
	}
	if check == "platform-owned" {
		if cm.Data["phase"] != "prepare" && cm.Data["phase"] != "enabled" {
			return false, nil
		}
		d, err := kube.AppsV1().Deployments("kube-system").Get(ctx, catalog.Owner, meta.GetOptions{})
		if err != nil {
			return false, err
		}
		return OwnedPolicies(ctx, dc, ns, record, fm.TAPRObjects(d.Spec.Template.Annotations[catalog.TenantProxyAnnotation] == "retired"))
	}
	var f fm.Framework
	if err := json.Unmarshal([]byte(cm.Data["inventory"]), &f); err != nil {
		return false, err
	}
	if f.Phase != cm.Data["phase"] || InventoryDigest(f) != scope {
		return false, nil
	}
	switch check {
	case "framework-owned":
		objects, err := f.Objects()
		if err != nil {
			return false, err
		}
		return OwnedPolicies(ctx, dc, ns, record, objects)
	case "framework-api", "market-api":
		objects, err := f.AppObjects()
		if err != nil {
			return false, err
		}
		if check == "market-api" {
			return FrameworkPolicies(ctx, dc, objects, "market-cluster-apps", "app-service-api", true)
		}
		if err := CheckAppServiceServer(ctx, dc); err != nil {
			return false, err
		}
		return FrameworkPolicies(ctx, dc, objects, "market-status-version", "app-service-api", false)
	case "market-receiver":
		objects, err := f.MarketObjects()
		if err != nil {
			return false, err
		}
		return FrameworkPolicies(ctx, dc, objects, "market-chart-read", "market-chart-repository", true)
	}
	return false, fmt.Errorf("unknown framework check %q", check)
}
