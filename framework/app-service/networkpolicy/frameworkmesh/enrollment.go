package frameworkmesh

import (
	"fmt"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const AuthEnrollmentName = "olares-auth-backend-enrollment"
const MigratedLabel = "traffic.olares.io/migrated-policy"

func Resource(kind string) (schema.GroupVersionResource, error) {
	switch kind {
	case "Server":
		return schema.GroupVersionResource{Group: policyGroup, Version: "v1beta3", Resource: "servers"}, nil
	case "HTTPRoute":
		return schema.GroupVersionResource{Group: gatewayGroup, Version: "v1", Resource: "httproutes"}, nil
	case "MeshTLSAuthentication":
		return schema.GroupVersionResource{Group: policyGroup, Version: "v1alpha1", Resource: "meshtlsauthentications"}, nil
	case "AuthorizationPolicy":
		return schema.GroupVersionResource{Group: policyGroup, Version: "v1alpha1", Resource: "authorizationpolicies"}, nil
	default:
		return schema.GroupVersionResource{}, fmt.Errorf("unsupported framework policy kind %q", kind)
	}
}

// EnrollmentRole is installed in os-framework only when legacy grants exist.
const EnrollmentRole = "olares-auth-backend-policy"
