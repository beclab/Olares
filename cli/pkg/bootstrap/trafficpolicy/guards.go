package trafficpolicy

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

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
	// Reserve the release version even for optional receivers delivered
	// alongside the mandatory set. Later publishers must choose a new name.
	initial, _ := json.Marshal(slices.Sorted(maps.Keys(d.files)))
	service := gate("olares-service-traffic", policyGroup, values("servicetrafficpolicies"),
		validation("request.operation == 'CREATE' && "+metadata+" && has(object.metadata.annotations) && '"+platform.Binding+"' in object.metadata.annotations && object.metadata.name.startsWith(object.spec.service + '-') && (("+writer+" && object.metadata.name == object.spec.service + '-v1' && !('"+platform.Publisher+"' in object.metadata.annotations)) || (!request.userInfo.username.startsWith('system:serviceaccount:') && (object.metadata.name != object.spec.service + '-v1' || (object.spec.service.startsWith('svc-') && !(object.spec.service in "+string(initial)+"))) && ('olares:traffic-publishers:' + object.spec.service) in request.userInfo.groups && object.metadata.annotations['"+platform.Publisher+"'] == request.userInfo.username))", "Only the controller or the authenticated service publisher may create immutable versions."))
	change := gate("olares-traffic-change", policyGroup, values("platformtrafficchanges"),
		validation("request.operation != 'DELETE' && "+metadata+" && !request.userInfo.username.startsWith('system:serviceaccount:') && (request.operation == 'CREATE' ? ("+admin+" && object.spec.requester == request.userInfo.username && !has(object.metadata.annotations)) : ('olares:traffic-reviewers' in request.userInfo.groups && !has(oldObject.metadata.annotations) && object.metadata.annotations.size() == 1 && object.metadata.annotations['"+platform.Reviewer+"'] == request.userInfo.username && request.userInfo.username != oldObject.spec.requester && object.spec == oldObject.spec))", "Only independent reviewers can approve an immutable switch request once."))
	// Restrict only the bootstrap metadata. Other installer phases must
	// continue to exchange checks and receipts in the same record's data.
	same := "has(object.metadata.annotations) && object.metadata.annotations == oldObject.metadata.annotations"
	bind := writer + " && oldObject.metadata.annotations['" + platform.BootstrapMarker + "'] == 'pending' && object.metadata.annotations['" + platform.Pins + "'] == oldObject.metadata.annotations['" + platform.Pins + "'] && object.metadata.annotations['" + platform.ReleaseDigest + "'] == oldObject.metadata.annotations['" + platform.ReleaseDigest + "'] && object.metadata.annotations['" + platform.FirstDigest + "'].startsWith('sha256:')"
	record := gate("olares-traffic-enrollment", "", values("configmaps"),
		validation("request.namespace != 'kube-system' || !(request.name == '"+controllerName+"' || request.name.startsWith('"+platform.SeedPrefix+"')) || (request.name == '"+controllerName+"' ? (request.operation != 'DELETE' && "+metadata+" && (request.operation == 'CREATE' ? ("+privileged+" && object.metadata.annotations['"+platform.ReleaseDigest+"'] == '"+platform.DeliveryDigest(d.files)+"' && object.metadata.annotations['"+platform.BootstrapMarker+"'] == 'pending') : (object.metadata.labels == oldObject.metadata.labels && ("+same+" || ("+bind+"))))) : ("+privileged+" && request.operation != 'UPDATE'))", "Only the installer may stage or clean release files. The installation binding is durable."))
	// The controller manifest already reserves all *-ready keys. Also
	// prevent other clients from submitting challenges or freezing the
	// record so a real controller can no longer publish a receipt.
	const observationName = "request.name == '" + controllerName + "' && (request.namespace == 'kube-system' || request.namespace.startsWith('user-space-'))"
	const mutable = "(!has(object.immutable) || !object.immutable) && !has(object.binaryData)"
	requester := "(" + privileged + " || request.userInfo.username=='system:serviceaccount:os-framework:app-service-runtime')"
	receipts := gate("olares-traffic-receipts", "", values("configmaps"), validation(
		"!("+observationName+") || request.operation=='DELETE' || ("+mutable+" && "+metadata+" && ("+writer+" || "+requester+"))",
		"Only trusted observation clients can write the mutable request record."))
	resources := append(append(append(service, change...), record...), receipts...)
	return append(resources, d.protectController(privileged)...)
}

// Guard the writer's management plane even when a workload has an
// overbroad RBAC binding. Never grant the installer business write access.
func (d *delivery) protectController(installer string) []*unstructured.Unstructured {
	const name = "'" + controllerName + "'"
	const control = "'system:kube-controller-manager'"
	const replica = "'system:serviceaccount:kube-system:replicaset-controller'"
	const deploy = "'system:serviceaccount:kube-system:deployment-controller'"
	const reserved = "request.name in [" + name + ", 'olares-platform-traffic-admin', 'olares-traffic-publisher', 'olares-traffic-reviewer', 'olares-traffic-reader', 'olares-traffic-delivery']"
	var result []*unstructured.Unstructured
	protect := func(id, group string, targets []any, expression string) {
		result = append(result, gate("olares-traffic-"+id, group, targets, validation(expression, "Traffic policy infrastructure is reserved for its installation authority."))...)
	}
	protect("schemas", "apiextensions.k8s.io", values("customresourcedefinitions"),
		"!(request.name in ['platformtrafficpolicies.traffic.olares.io','servicetrafficpolicies.traffic.olares.io','platformtrafficchanges.traffic.olares.io']) || ("+installer+" && request.operation != 'DELETE')")
	protect("delegation", rbacGroup, values("clusterroles", "clusterrolebindings", "roles", "rolebindings"),
		"!("+reserved+") || "+installer)
	protect("writer-identity", "", values("serviceaccounts"),
		"request.namespace != 'kube-system' || request.name != "+name+" || "+installer)
	protect("writer-deployment", "apps", values("deployments", "deployments/scale"),
		"request.namespace != 'kube-system' || request.name != "+name+" || "+installer+
			" || (request.operation == 'UPDATE' && request.userInfo.username in ["+control+","+deploy+"] && object.spec == oldObject.spec)")
	protect("writer-replicas", "apps", values("replicasets"),
		"request.namespace != 'kube-system' || request.operation == 'DELETE' || !has(object.spec.template.spec.serviceAccountName) || object.spec.template.spec.serviceAccountName != "+name+
			" || (request.userInfo.username in ["+control+","+deploy+"] && object.metadata.ownerReferences.exists(o,o.kind=='Deployment' && o.name=="+name+"))")
	protect("writer-pods", "", values("pods", "pods/ephemeralcontainers"),
		"request.namespace != 'kube-system' || request.operation == 'DELETE' || !has(object.spec.serviceAccountName) || object.spec.serviceAccountName != "+name+
			" || (request.userInfo.username in ["+control+","+replica+"] && object.metadata.ownerReferences.exists(o,o.kind=='ReplicaSet' && o.name.startsWith('"+controllerName+"-')))")
	protect("writer-tokens", "", values("serviceaccounts/token"),
		"request.namespace != 'kube-system' || request.name != "+name+
			" || ('system:nodes' in request.userInfo.groups && has(object.spec.boundObjectRef) && object.spec.boundObjectRef.kind=='Pod' && object.spec.boundObjectRef.name.startsWith('"+controllerName+"-'))")
	protect("writer-secrets", "", values("secrets"),
		"request.namespace != 'kube-system' || request.operation == 'DELETE' || !has(object.metadata.annotations) || !('kubernetes.io/service-account.name' in object.metadata.annotations) || object.metadata.annotations['kubernetes.io/service-account.name'] != "+name)
	protect("middleware-secret", "", values("secrets"),
		"request.userInfo.username != 'system:serviceaccount:os-platform:middleware-operator' || "+
			"(request.operation == 'CREATE' && request.namespace == 'os-platform' && request.name == 'pgcluster-admin' && object.type == 'Opaque')")
	// RBAC cannot limit create by resourceNames. In particular, a named
	// bind on the release role must never become arbitrary delegation.
	const runtimeUser = "'system:serviceaccount:os-framework:app-service-runtime'"
	const webhookUser = "'system:serviceaccount:os-framework:app-admission'"
	const internal = "request.userInfo.username != " + runtimeUser + " || "
	const subject = "object.subjects.size() == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].namespace == 'kube-system' && object.subjects[0].name == " + name
	const ordinaryBinding = "(!request.name.startsWith('system:') && (!request.name.startsWith('olares-') || request.name.startsWith('olares-mesh-'))) && (request.operation == 'DELETE' || (object.roleRef.name == 'olares-release-mesh-writer' ? (request.resource.resource == 'rolebindings' && (request.namespace.startsWith('user-space-') || request.namespace.startsWith('user-system-') || request.namespace in ['os-framework','os-protected']) && request.name.startsWith('olares-mesh-') && " + subject + ") : (!object.roleRef.name.startsWith('olares-') && !(object.roleRef.name in ['cluster-admin','admin','olares-app-service-runtime','olares-app-admission','olares-platform-traffic-admin']) && object.subjects.all(s, s.kind != 'Group' && ((s.kind == 'ServiceAccount' && !(s.namespace in ['kube-system','os-mesh','os-platform','os-app-access']) && !(s.name in ['app-service-runtime','app-admission','os-internal']) && !(s.namespace=='os-framework' && s.name in ['authelia-backend','files-server','search3','search3-monitor','search3-validation'])) || (s.kind == 'User' && !s.name.startsWith('system:')))))))"
	// These pre-installed roles only read the named tenant database/NATS inputs.
	// Never let an app substitute a caller, bind at cluster scope or swap scopes.
	const middlewareBinding = "request.resource.resource=='rolebindings' && ((request.name=='olares-middleware-user-space' && request.namespace.startsWith('user-space-')) || (request.name=='olares-middleware-user-system' && request.namespace.startsWith('user-system-'))) && " +
		"(request.operation=='DELETE' || (object.roleRef.kind=='ClusterRole' && object.roleRef.name==request.name && object.subjects.size()==1 && object.subjects[0].kind=='ServiceAccount' && object.subjects[0].name=='middleware-operator' && object.subjects[0].namespace=='os-platform'))"
	const callerLookup = "request.resource.resource == 'rolebindings' && !request.namespace.startsWith('os-') && !request.namespace.startsWith('kube-') && request.namespace != 'default' && (request.operation == 'DELETE' || (" +
		"namespaceObject != null && namespaceObject.metadata.labels['gateway.olares.io/in-cluster-caller'] == 'true' && object.metadata.ownerReferences.size() == 1 && object.metadata.ownerReferences[0].kind == 'Namespace' && object.metadata.ownerReferences[0].name == request.namespace && object.metadata.ownerReferences[0].apiVersion == 'v1' && object.metadata.ownerReferences[0].uid != '' && " +
		"object.roleRef.kind == 'ClusterRole' && object.roleRef.name == request.name && object.subjects.size() == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].namespace == 'os-framework' && object.subjects[0].name == 'app-admission'))"
	// Prevent an installer from forwarding its own permissions into the
	// control plane through an unrelated namespaced Role or RoleBinding.
	protect("runtime-rbac-scope", rbacGroup, values("roles", "rolebindings"), internal+
		"(!request.namespace.startsWith('kube-') && !request.namespace.startsWith('os-') && request.namespace != 'default') || "+
		"(request.namespace in ['os-network','os-platform'] && request.name.startsWith('user-space-') && request.name.endsWith(':bfl:'+request.namespace)) || "+
		"(request.resource.resource=='rolebindings' && request.namespace in ['os-framework','os-protected'] && request.name.startsWith('olares-mesh-') && (request.operation=='DELETE' || object.roleRef.name=='olares-release-mesh-writer'))")
	protect("runtime-bindings", rbacGroup, values("rolebindings", "clusterrolebindings"), internal+
		"(request.name == 'olares-admission-caller-secrets' ? ("+callerLookup+") : (request.name.startsWith('olares-middleware-user-') ? ("+middlewareBinding+") : ("+ordinaryBinding+")))")
	protect("runtime-roles", rbacGroup, values("roles", "clusterroles"), internal+
		"(!request.name.startsWith('system:') && !request.name.startsWith('olares-') && !(request.name in ['cluster-admin','admin','edit','view']) && (request.operation == 'DELETE' || (!has(object.aggregationRule) && (!has(object.metadata.labels) || object.metadata.labels.all(k, !k.startsWith('rbac.authorization.k8s.io/aggregate-to-'))))))")
	// Kubernetes NetworkPolicy selects labels. Bind both directions so an
	// unrelated Pod cannot inherit a platform selector or use its account.
	const platformIdentity = "request.operation == 'DELETE' || !(request.namespace in ['os-framework','os-platform']) || ((" +
		"request.namespace == 'os-framework' && " +
		"((variables.app == 'files') == (variables.account == 'files-server')) && " +
		"((variables.app == 'authelia-backend') == (variables.account == 'authelia-backend')) && " +
		"((variables.app == 'search3') == (variables.account == 'search3')) && " +
		"((variables.app == 'search3monitor') == (variables.account == 'search3-monitor')) && " +
		"((variables.app == 'search3-validation') == (variables.account == 'search3-validation'))) || (" +
		"request.namespace == 'os-platform' && " +
		"((variables.app == 'tapr-middleware') == (variables.account == 'middleware-operator')) && " +
		"((variables.app == 'lldap') == (variables.account == 'lldap'))))"
	workload := gate("olares-traffic-workload-identity", "", values("pods"), validation(platformIdentity, "Platform Pod labels and dedicated service accounts must match."))
	workload[0].Object["spec"].(object)["variables"] = []any{
		object{"name": "app", "expression": "has(object.metadata.labels) && 'app' in object.metadata.labels ? object.metadata.labels['app'] : ''"},
		object{"name": "account", "expression": "has(object.spec.serviceAccountName) ? object.spec.serviceAccountName : ''"},
	}
	result = append(result, workload...)
	protect("runtime-accounts", "", values("serviceaccounts", "pods", "serviceaccounts/token"), internal+
		"(!request.namespace.startsWith('kube-') && !request.namespace.startsWith('os-'))")
	protect("runtime-workloads", "apps", values("deployments", "deployments/scale", "replicasets", "daemonsets", "statefulsets", "statefulsets/scale"), internal+
		"(!request.namespace.startsWith('kube-') && !request.namespace.startsWith('os-'))")
	protect("runtime-jobs", "batch", values("jobs", "cronjobs"), internal+
		"(!request.namespace.startsWith('kube-') && !request.namespace.startsWith('os-'))")
	protect("runtime-secrets", "", values("secrets"), internal+
		"(!request.namespace.startsWith('kube-') && (!request.namespace.startsWith('os-') || request.namespace in ['os-framework','os-gateway']) && (request.operation == 'DELETE' || !has(object.type) || object.type != 'kubernetes.io/service-account-token'))")
	protect("runtime-namespaces", "", values("namespaces"), internal+
		"(!request.name.startsWith('kube-') && !request.name.startsWith('os-') && request.name != 'default')")
	protect("admission-registration", "admissionregistration.k8s.io", values("validatingwebhookconfigurations", "mutatingwebhookconfigurations"),
		"request.userInfo.username != "+webhookUser+" || request.operation == 'DELETE' || (request.name in ['sandbox-webhook','gpu-limit-webhook','cron-workflow-webhook','run-as-user-webhook','olares-cli-credential-webhook','app-label-webhook','macvlan-init-webhook','pod-arch-nodeselector-webhook','appns-validating-webhook','tls-replica-mount-guard','provider-validating-webhook','user-validating-webhook','applicationmanager-validating-webhook','argo-resource-validating-webhook','macvlan-annotation-webhook','olares-app-access-catalog'] && object.webhooks.all(w,has(w.clientConfig.service) && w.clientConfig.service.name=='app-admission' && w.clientConfig.service.namespace=='os-framework'))")
	return append(result, d.activationProxyGuard()...)
}

// The shared proxy uses the host network. BFL only applies it when absent.
// A namespace-scoped patch on that name would otherwise let a tenant
// replace the proxy or select a different ServiceAccount.
func (d *delivery) activationProxyGuard() []*unstructured.Unstructured {
	const applies = "request.namespace=='os-network' && request.userInfo.username.startsWith('system:serviceaccount:user-space-') && request.userInfo.username.endsWith(':bytetrade-controller')"
	const pod = "variables.p"
	const container = "variables.c"
	const shape = "request.operation=='CREATE' && request.name=='l4-bfl-proxy' && !has(object.metadata.ownerReferences) && !has(object.metadata.finalizers) && object.spec.replicas==1 && " +
		"object.spec.strategy.type=='Recreate' && !has(object.spec.template.metadata.annotations) && " +
		"variables.p.dnsPolicy=='ClusterFirstWithHostNet' && !has(variables.p.dnsConfig) && !has(variables.p.nodeName) && " +
		"variables.p.serviceAccountName=='os-network-internal' && variables.p.hostNetwork && variables.p.containers.size()==1 && " +
		"!has(variables.p.volumes) && !has(variables.p.initContainers) && !has(variables.p.hostAliases) && !has(variables.p.runtimeClassName) && " +
		"(!has(variables.p.hostPID)||!variables.p.hostPID) && (!has(variables.p.hostIPC)||!variables.p.hostIPC) && " +
		"variables.c.ports.size()==1 && variables.c.ports[0].containerPort==443 && variables.c.ports[0].protocol=='TCP' && " +
		"variables.c.name=='proxy' && !has(variables.c.args) && !has(variables.c.lifecycle) && !has(variables.c.securityContext) && " +
		"variables.c.command==['/l4-bfl-proxy','-v','4','-xds-tcp-idle-timeout','1h','-xds-http-stream-idle-timeout','1h','-xds-connect-timeout','5s'] && " +
		"variables.c.env.size()==1 && variables.c.env[0].name=='NODE_IP' && variables.c.env[0].valueFrom.fieldRef.fieldPath=='status.hostIP' && !has(variables.c.envFrom) && " +
		"!has(variables.c.livenessProbe.httpGet.host) && !has(variables.c.readinessProbe.httpGet.host) && " +
		"!has(variables.c.startupProbe) && variables.c.livenessProbe.httpGet.path=='/healthz' && variables.c.readinessProbe.httpGet.path=='/readyz'"
	test := "!(" + applies + ") || (" + shape + " && " + container + ".image==" + fmt.Sprintf("%q", d.proxyImage) + ")"
	objects := gate("olares-traffic-activation-proxy", "apps", values("deployments"), validation(test, "Tenant activation may only create the bundled L4 proxy."))
	objects[0].Object["spec"].(object)["variables"] = []any{object{"name": "p", "expression": "object.spec.template.spec"}, object{"name": "c", "expression": pod + ".containers[0]"}}
	return objects
}
