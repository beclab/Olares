package security

import "strings"

const SharedEntranceNetworkPolicyName = "shared-entrance-np"

// NamespaceIngressPolicyName maps the pre-upgrade identities used in stored
// cutover evidence to the policies emitted by the namespace ingress writer.
func NamespaceIngressPolicyName(name string) string {
	switch name {
	case "underlayer-system-np", "others-np", "os-system-np", "files-np",
		"system-provider-np", "system-middleware-np", "opentelemetry-collector-np",
		"os-network-np", "os-protected-np", "user-space-np", "user-system-np":
		return "olares-namespace-" + strings.TrimSuffix(name, "-np") + "-ingress"
	default:
		return name
	}
}
