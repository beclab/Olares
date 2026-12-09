package utils

import (
	"context"
	"fmt"
	"reflect"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	core "k8s.io/api/core/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
)

// EnrollFirstWizard is called only by first-user installation. Tenant app-service
// never receives permission to select the anonymous browser namespace.
func EnrollFirstWizard(ctx context.Context, cfg *rest.Config, space string) error {
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	return enrollFirstWizard(ctx, kube, space)
}

func enrollFirstWizard(ctx context.Context, kube kubernetes.Interface, space string) error {
	ns, err := kube.CoreV1().Namespaces().Get(ctx, space, meta.GetOptions{})
	if err != nil {
		return err
	}
	if !catalog.WizardNamespace(space) || ns.UID == "" || ns.DeletionTimestamp != nil {
		return fmt.Errorf("invalid Wizard namespace %s", space)
	}
	records := kube.CoreV1().ConfigMaps("kube-system")
	record, err := records.Get(ctx, catalog.WizardEnrollment, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		record, err = records.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: catalog.WizardEnrollment, Namespace: "kube-system", Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, Immutable: ptr.To(true), Data: map[string]string{"namespace": space, "namespaceUID": string(ns.UID)}}, meta.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			record, err = records.Get(ctx, catalog.WizardEnrollment, meta.GetOptions{})
		}
	}
	if err != nil {
		return err
	}
	if !catalog.WizardEnrolled(record, ns) {
		return fmt.Errorf("first Wizard enrollment belongs to another namespace or incarnation")
	}
	return ensureEnrollmentRole(ctx, kube, meta.ObjectMeta{Name: catalog.WizardEnrollment, Namespace: space, Labels: map[string]string{catalog.OwnerLabel: catalog.Owner}}, fm.WizardRoleRules())
}

func WaitForFirstWizard(ctx context.Context, cfg *rest.Config, space string) error {
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) { return firstWizardReady(ctx, kube, dc, space) })
	if err != nil {
		return fmt.Errorf("waiting for enrolled Wizard route and ingress in %s: %w", space, err)
	}
	return nil
}

func firstWizardReady(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, space string) (bool, error) {
	ns, err := kube.CoreV1().Namespaces().Get(ctx, space, meta.GetOptions{})
	if err != nil {
		return false, err
	}
	record, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, catalog.WizardEnrollment, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !catalog.WizardEnrolled(record, ns) {
		return false, fmt.Errorf("Wizard enrollment no longer selects %s", space)
	}
	svc, err := kube.CoreV1().Services(space).Get(ctx, "wizard", meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !catalog.WizardNodePort(svc, space) {
		return false, fmt.Errorf("unexpected first Wizard Service in %s", space)
	}
	for _, o := range fm.WizardObjects(space) {
		gvr, err := fm.Resource(o.GetKind())
		if err != nil {
			return false, err
		}
		live, err := dc.Resource(gvr).Namespace(space).Get(ctx, o.GetName(), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		ref := meta.GetControllerOf(live)
		if live.GetDeletionTimestamp() != nil || live.GetLabels()[catalog.OwnerLabel] != catalog.Owner || live.GetLabels()[fm.MigratedLabel] != catalog.WizardEnrollment ||
			live.GetAnnotations()["meta.helm.sh/release-name"] != "" ||
			ref == nil || ref.Kind != "Service" || ref.APIVersion != "v1" || ref.Name != "wizard" || ref.UID != svc.UID || len(live.GetOwnerReferences()) != 1 ||
			!reflect.DeepEqual(live.Object["spec"], o.Object["spec"]) || (o.GetKind() == "HTTPRoute" && !launcher.RouteAccepted(live, "wizard-http")) {
			return false, nil
		}
	}
	in, err := kube.NetworkingV1().NetworkPolicies(space).Get(ctx, catalog.Prefix+catalog.WizardPolicy, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return in.DeletionTimestamp == nil && in.Labels[catalog.OwnerLabel] == catalog.Owner && len(in.OwnerReferences) == 0 &&
		in.Annotations["meta.helm.sh/release-name"] == "" && equality.Semantic.DeepEqual(in.Spec, catalog.WizardIngress(space).Spec), nil
}
