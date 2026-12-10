package utils

import (
	"context"
	"fmt"
	"time"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	record, err := kube.CoreV1().ConfigMaps("kube-system").Get(ctx, catalog.WizardEnrollment, meta.GetOptions{})
	if err != nil {
		return err
	}
	ns, err := kube.CoreV1().Namespaces().Get(ctx, space, meta.GetOptions{})
	if err != nil {
		return err
	}
	if !catalog.WizardEnrolled(record, ns) {
		return fmt.Errorf("first Wizard enrollment does not select %s", space)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return observation.Wait(ctx, kube, "wizard", space)
}
