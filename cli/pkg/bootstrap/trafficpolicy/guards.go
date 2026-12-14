package trafficpolicy

import (
	"fmt"
	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func validation(expr, message string) object {
	return object{"expression": expr, "message": message}
}

func gate(name, group string, resources []any, checks ...any) []*unstructured.Unstructured {
	const gv = "admissionregistration.k8s.io/v1"
	match := object{"apiGroups": values(group), "apiVersions": values("*"), "operations": values("CREATE", "UPDATE", "DELETE"), "resources": resources}
	spec := object{"failurePolicy": "Fail", "matchConstraints": object{"resourceRules": []any{match}}, "validations": checks}
	return []*unstructured.Unstructured{
		resource(gv, "ValidatingAdmissionPolicy", name, object{"spec": spec}),
		resource(gv, "ValidatingAdmissionPolicyBinding", name, object{"spec": object{"policyName": name, "validationActions": values("Deny")}}),
	}
}

// RBAC authorizes verbs. Admission scopes creation to the authenticated
// publisher and prevents impersonating a reviewer through object metadata.
func (d *delivery) guard(root *unstructured.Unstructured) []*unstructured.Unstructured {
	const writer = "request.userInfo.username == '" + controllerUser + "'"
	const admin = "'olares:platform-traffic-admins' in request.userInfo.groups && !request.userInfo.username.startsWith('system:serviceaccount:')"
	const metadata = "!has(object.metadata.ownerReferences) && !has(object.metadata.finalizers)"
	const sameBinding = "object.metadata.annotations['" + platform.Binding + "'] == oldObject.metadata.annotations['" + platform.Binding + "']"
	const pending = platform.Pending
	privileged := fmt.Sprintf("request.userInfo.username == %q", d.installer)
	// Administrators can select a proposal by name. They cannot directly
	// replace any rule, approval reference, bound UID or status.
	sameExceptRequest := "oldObject.metadata.annotations.all(k, k == '" + pending + "' || (k in object.metadata.annotations && object.metadata.annotations[k] == oldObject.metadata.annotations[k])) && object.metadata.annotations.all(k, k == '" + pending + "' || k in oldObject.metadata.annotations)"
	root.Object["spec"].(object)["validations"] = []any{
		validation("request.operation != 'DELETE' && "+metadata+" && ("+writer+" || (request.operation == 'UPDATE' && (!has(request.subResource) || request.subResource == '') && "+admin+" && object.spec == oldObject.spec && "+sameExceptRequest+"))", "Only the controller may initialize, switch or attest a selection."),
		validation("request.operation != 'UPDATE' || "+sameBinding, "Preserve the installation binding."),
	}
	service := gate("olares-service-traffic", policyGroup, values("servicetrafficpolicies"),
		validation("request.operation == 'CREATE' && "+metadata+" && has(object.metadata.annotations) && '"+platform.Binding+"' in object.metadata.annotations && object.metadata.name.startsWith(object.spec.service + '-') && (("+writer+" && object.metadata.name == object.spec.service + '-v1' && !('"+platform.Publisher+"' in object.metadata.annotations)) || (!request.userInfo.username.startsWith('system:serviceaccount:') && object.metadata.name != object.spec.service + '-v1' && ('olares:traffic-publishers:' + object.spec.service) in request.userInfo.groups && object.metadata.annotations['"+platform.Publisher+"'] == request.userInfo.username))", "Only the controller or the authenticated service publisher may create immutable versions."))
	change := gate("olares-traffic-change", policyGroup, values("platformtrafficchanges"),
		validation("request.operation != 'DELETE' && "+metadata+" && !request.userInfo.username.startsWith('system:serviceaccount:') && (request.operation == 'CREATE' ? ("+admin+" && object.spec.requester == request.userInfo.username && !has(object.metadata.annotations)) : ('olares:traffic-reviewers' in request.userInfo.groups && !has(oldObject.metadata.annotations) && object.metadata.annotations.size() == 1 && object.metadata.annotations['"+platform.Reviewer+"'] == request.userInfo.username && request.userInfo.username != oldObject.spec.requester && object.spec == oldObject.spec))", "Only independent reviewers can approve an immutable switch request once."))
	// Restrict only the bootstrap metadata. Other installer phases must
	// continue to exchange checks and receipts in the same record's data.
	same := "has(object.metadata.annotations) && object.metadata.annotations == oldObject.metadata.annotations"
	bind := writer + " && oldObject.metadata.annotations['" + platform.BootstrapMarker + "'] == 'pending' && object.metadata.annotations['" + platform.Pins + "'] == oldObject.metadata.annotations['" + platform.Pins + "'] && object.metadata.annotations['" + platform.FirstDigest + "'].startsWith('sha256:')"
	record := gate("olares-traffic-enrollment", "", values("configmaps"),
		validation("request.namespace != 'kube-system' || !(request.name == '"+controllerName+"' || request.name.startsWith('"+platform.SeedPrefix+"')) || (request.name == '"+controllerName+"' ? (request.operation != 'DELETE' && "+metadata+" && (request.operation == 'CREATE' ? ("+privileged+" && object.metadata.annotations['"+platform.BootstrapMarker+"'] == 'pending') : (object.metadata.labels == oldObject.metadata.labels && ("+same+" || ("+bind+"))))) : ("+privileged+" && request.operation != 'UPDATE'))", "Only the installer may stage or clean release files. The installation binding is durable."))
	return append(append(service, change...), record...)
}
