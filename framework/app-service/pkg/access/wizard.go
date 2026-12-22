package access

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"strings"

	iam "github.com/beclab/api/iam/v1alpha2"
	admission "k8s.io/api/admission/v1"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const WizardPin = Group + "/wizard-entry"
const wizardManager = "app.kubernetes.io/managed-by"

var WizardUsers = iam.SchemeGroupVersion.WithResource("users")

// The installer pins the original identities on the Service. Keep this anchor
// even after disabling the NodePort, including when BFL already removed the Deployment.
type WizardBinding struct {
	Owner, Node         string
	Deployment, Account types.UID
}

func WizardRelease(o metav1.Object, ns string) bool {
	return o.GetUID() != "" && o.GetNamespace() == ns && o.GetDeletionTimestamp() == nil &&
		o.GetLabels()[wizardManager] == "Helm" && o.GetAnnotations()["meta.helm.sh/release-name"] == "wizard" &&
		o.GetAnnotations()["meta.helm.sh/release-namespace"] == ns
}

func WizardService(s *core.Service) bool {
	if !WizardRelease(s, s.Namespace) || len(s.Spec.ExternalIPs) != 0 || s.Spec.PublishNotReadyAddresses ||
		len(s.Spec.Ports) != 1 || !maps.Equal(s.Spec.Selector, map[string]string{"app": "wizard"}) {
		return false
	}
	p := s.Spec.Ports[0]
	return p.Protocol == core.ProtocolTCP && p.Port == 80 && p.TargetPort == intstr.FromInt32(80) &&
		((s.Spec.Type == core.ServiceTypeNodePort && s.Spec.ExternalTrafficPolicy == core.ServiceExternalTrafficPolicyLocal && p.NodePort == 30180) ||
			(s.Spec.Type == core.ServiceTypeClusterIP && s.Spec.ExternalTrafficPolicy == "" && p.NodePort == 0))
}

func (r Registry) Wizard(ctx context.Context, ns *core.Namespace, s *core.Service, installation types.UID) (WizardBinding, bool, error) {
	var empty WizardBinding
	owner := ns.Labels["bytetrade.io/ns-owner"]
	fields := strings.SplitN(s.Annotations[WizardPin], "/", 7)
	if installation == "" || ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != core.NamespaceActive ||
		ns.Name != "user-space-"+owner || len(validation.IsDNS1123Label(owner)) != 0 || ns.Labels["bytetrade.io/ns-type"] != "user-space" ||
		s.Namespace != ns.Name || s.Name != "wizard" || s.ResourceVersion == "" || !WizardService(s) ||
		len(fields) != 7 || fields[0] != string(installation) || fields[1] != string(ns.UID) ||
		fields[2] == "" || fields[2] != ns.Labels[Group+"/tenant-uid"] || fields[3] != string(s.UID) || fields[4] == "" || fields[5] == "" {
		return empty, false, fmt.Errorf("invalid Wizard enrollment")
	}
	node, ip, _ := strings.Cut(fields[6], "@")
	if _, err := netip.ParsePrefix(ip); node == "" || err != nil {
		return empty, false, fmt.Errorf("invalid Wizard node pin")
	}
	user, err := r.Dynamic.Resource(WizardUsers).Get(ctx, owner, metav1.GetOptions{})
	if err != nil {
		return empty, false, err
	}
	if user.GetName() != owner || string(user.GetUID()) != fields[2] || user.GetDeletionTimestamp() != nil {
		return empty, false, fmt.Errorf("Wizard tenant changed")
	}
	return WizardBinding{Owner: owner, Node: fields[6], Deployment: types.UID(fields[4]), Account: types.UID(fields[5])}, user.GetAnnotations()["bytetrade.io/wizard-status"] == "completed", nil
}

func (b WizardBinding) OwnsDeployment(d *apps.Deployment) bool {
	return d.Name == "wizard" && d.UID == b.Deployment && WizardRelease(d, "user-space-"+b.Owner) &&
		d.Spec.Template.Spec.ServiceAccountName == "bfl-wizard" && d.Spec.Template.Labels["app"] == "wizard" &&
		len(d.OwnerReferences) == 0
}

// A missing Deployment is expected on upgrades. A same-name replacement is not.
func (b WizardBinding) Workload(ctx context.Context, k kubernetes.Interface) (*apps.Deployment, error) {
	ns := "user-space-" + b.Owner
	sa, err := k.CoreV1().ServiceAccounts(ns).Get(ctx, "bfl-wizard", metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if sa.UID != b.Account || !WizardRelease(sa, ns) {
		return nil, fmt.Errorf("Wizard account changed")
	}
	d, err := k.AppsV1().Deployments(ns).Get(ctx, "wizard", metav1.GetOptions{})
	if err != nil {
		return nil, absent(err, "apps", "deployments", "wizard")
	}
	if !b.OwnsDeployment(d) {
		return nil, fmt.Errorf("Wizard deployment changed or terminating")
	}
	return d, nil
}

func (b WizardBinding) OwnsPolicy(o metav1.Object) bool {
	refs := o.GetOwnerReferences()
	return o.GetNamespace() == "user-space-"+b.Owner && o.GetLabels()[wizardManager] == Executor &&
		len(refs) == 1 && refs[0] == (metav1.OwnerReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "wizard", UID: b.Deployment})
}

// Preserve the ClusterIP, DNS name and UID used by the gateway.
func CloseWizardPort(s *core.Service) {
	s.Spec.Type = core.ServiceTypeClusterIP
	s.Spec.ExternalTrafficPolicy = ""
	s.Spec.Ports[0].NodePort = 0
}

func wizardMutation(req admission.AdmissionRequest) bool {
	if !strings.HasPrefix(req.Namespace, "user-space-") {
		return false
	}
	if req.Name == "wizard" {
		return req.Operation == admission.Update && req.Resource.Group == "" && req.Resource.Resource == "services" ||
			req.Operation == admission.Delete && req.Resource.Group == "apps" && req.Resource.Resource == "deployments"
	}
	return req.Operation == admission.Delete && (req.Name == "wizard-entry" || req.Name == "wizard-entry-index")
}

func matchesWizardDelete(req admission.AdmissionRequest, old metav1.Object) bool {
	var opts metav1.DeleteOptions
	if json.Unmarshal(req.Options.Raw, &opts) != nil || opts.Preconditions == nil {
		return false
	}
	pre := opts.Preconditions
	return pre.UID != nil && *pre.UID == old.GetUID() && pre.ResourceVersion != nil && *pre.ResourceVersion == old.GetResourceVersion() &&
		opts.OrphanDependents == nil && (opts.PropagationPolicy == nil || *opts.PropagationPolicy == metav1.DeletePropagationBackground)
}

func (a Authority) admitWizard(ctx context.Context, r Registry, ns *core.Namespace, req admission.AdmissionRequest) bool {
	var old unstructured.Unstructured
	if a.withdrawOnly || a.installation == "" || old.UnmarshalJSON(req.OldObject.Raw) != nil || old.GetName() != req.Name ||
		old.GetNamespace() != ns.Name || old.GetUID() == "" || old.GetResourceVersion() == "" || old.GetDeletionTimestamp() != nil || len(old.GetFinalizers()) != 0 {
		return false
	}
	gvk := old.GroupVersionKind()
	if req.Kind.Group != req.Resource.Group || req.Kind.Version != req.Resource.Version ||
		gvk.Group != req.Kind.Group || gvk.Version != req.Kind.Version || gvk.Kind != req.Kind.Kind {
		return false
	}
	if req.Operation == admission.Delete && !matchesWizardDelete(req, &old) {
		return false
	}
	svc, err := r.Client.CoreV1().Services(ns.Name).Get(ctx, "wizard", metav1.GetOptions{})
	if err != nil {
		return false
	}
	b, completed, err := r.Wizard(ctx, ns, svc, a.installation)
	if err != nil {
		return false
	}
	// Withdrawing ingress is also required before completion if the endpoint
	// becomes unready. Older policies only have the namespace and installation pins.
	if req.Resource.Group == "networking.k8s.io" {
		return b.networkPolicy(req, ns, a.installation)
	}
	if !completed {
		return false
	}
	d, err := b.Workload(ctx, r.Client)
	if err != nil {
		return false
	}
	if req.Operation == admission.Update {
		return closesWizardPort(req, svc, &old)
	}
	if svc.Spec.Type != core.ServiceTypeClusterIP {
		return false
	}
	switch req.Resource.Group + "/" + req.Resource.Version + "/" + req.Resource.Resource + "/" + req.Kind.Kind {
	case "apps/v1/deployments/Deployment":
		return req.Name == "wizard" && d != nil && old.GetUID() == d.UID && old.GetResourceVersion() == d.ResourceVersion
	case "policy.linkerd.io/v1beta3/servers/Server":
		return req.Name == "wizard-entry" && b.OwnsPolicy(&old)
	case "policy.linkerd.io/v1alpha1/networkauthentications/NetworkAuthentication",
		"policy.linkerd.io/v1alpha1/authorizationpolicies/AuthorizationPolicy",
		"gateway.networking.k8s.io/v1/httproutes/HTTPRoute":
		return b.OwnsPolicy(&old)
	}
	return false
}

func (b WizardBinding) networkPolicy(req admission.AdmissionRequest, ns *core.Namespace, installation types.UID) bool {
	var p net.NetworkPolicy
	if req.Resource.Resource != "networkpolicies" || req.Kind.Kind != "NetworkPolicy" || req.Kind.Version != "v1" || req.Name != "wizard-entry" ||
		json.Unmarshal(req.OldObject.Raw, &p) != nil || !IngressOnly(p.Spec) || len(p.OwnerReferences) != 0 {
		return false
	}
	pin := p.Annotations[WorkloadKey]
	return p.Labels[wizardManager] == Executor && p.Labels[Group+"/network-uid"] == string(ns.UID) &&
		p.Annotations[Group+"/network-installation"] == string(installation) && (pin == "" || pin == string(b.Deployment)) &&
		maps.Equal(p.Spec.PodSelector.MatchLabels, map[string]string{"app": "wizard", "linkerd.io/control-plane-ns": "os-mesh"}) && len(p.Spec.PodSelector.MatchExpressions) == 0
}

func closesWizardPort(req admission.AdmissionRequest, svc *core.Service, old metav1.Object) bool {
	var before, after core.Service
	if req.Kind.Kind != "Service" || req.Resource.Version != "v1" || svc.UID != old.GetUID() || svc.ResourceVersion != old.GetResourceVersion() ||
		svc.Spec.Type != core.ServiceTypeNodePort || json.Unmarshal(req.OldObject.Raw, &before) != nil || !WizardService(&before) || json.Unmarshal(req.Object.Raw, &after) != nil {
		return false
	}
	CloseWizardPort(&before)
	before.ManagedFields, after.ManagedFields = nil, nil
	return reflect.DeepEqual(before, after)
}
