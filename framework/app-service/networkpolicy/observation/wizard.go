package observation

import (
	"context"
	"fmt"
	"reflect"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	fm "github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/launcher"
	equality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

func Wizard(ctx context.Context, kube kubernetes.Interface, dc dynamic.Interface, space string) (bool, error) {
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
