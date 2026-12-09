package networkpolicy

import (
	"maps"
	"strings"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const WizardEnrollment = "olares-wizard-activation"
const WizardPolicy = "wizard-browser-ingress"

func WizardNamespace(name string) bool {
	tenant, ok := strings.CutPrefix(name, "user-space-")
	return ok && tenantName("user-system-"+tenant) != ""
}

// The installer pins the first namespace incarnation outside tenant control.
func WizardEnrolled(record *core.ConfigMap, ns *core.Namespace) bool {
	return WizardNamespace(ns.Name) && ns.UID != "" && ns.DeletionTimestamp == nil &&
		record.Namespace == "kube-system" && record.Name == WizardEnrollment && record.DeletionTimestamp == nil &&
		len(record.OwnerReferences) == 0 && record.Annotations["meta.helm.sh/release-name"] == "" &&
		record.Immutable != nil && *record.Immutable && record.Labels[OwnerLabel] == Owner &&
		record.Data["namespace"] == ns.Name && record.Data["namespaceUID"] == string(ns.UID)
}

func WizardNodePort(s *core.Service, ns string) bool {
	if !WizardNamespace(ns) || s.Name != "wizard" || s.Namespace != ns || s.UID == "" || s.DeletionTimestamp != nil ||
		s.Spec.Type != core.ServiceTypeNodePort || !maps.Equal(s.Spec.Selector, map[string]string{"app": "wizard"}) ||
		s.Labels[OwnerLabel] != "Helm" || s.Annotations["meta.helm.sh/release-name"] != "wizard" ||
		s.Annotations["meta.helm.sh/release-namespace"] != ns || len(s.Spec.Ports) != 1 {
		return false
	}
	p := s.Spec.Ports[0]
	return p.Protocol == core.ProtocolTCP && p.Port == 80 && p.TargetPort == intstr.FromInt32(80) && p.NodePort == 30180
}

func WizardIngress(namespace string) netv1.NetworkPolicy {
	listener := rules.Receiver("wizard-http")
	return tenantIngress(WizardPolicy, namespace, listener.Selector, netv1.NetworkPolicyIngressRule{Ports: []netv1.NetworkPolicyPort{TCP(listener.Port)}})
}

func WizardServiceOwner(svc *core.Service) meta.OwnerReference {
	ref := meta.NewControllerRef(svc, core.SchemeGroupVersion.WithKind("Service"))
	ref.BlockOwnerDeletion = nil
	return *ref
}
