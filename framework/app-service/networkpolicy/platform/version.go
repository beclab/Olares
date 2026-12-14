package platform

import (
	"crypto/sha256"
	"fmt"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Epoch binds a receipt to both object incarnations as well as the content.
// It is not a substitute for rechecking the operation's effective resources.
func Epoch(root *unstructured.Unstructured, digest string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%s", root.GetAnnotations()[Binding], root.GetUID(), root.GetGeneration(), digest))))
}

func CompiledEpoch(root *unstructured.Unstructured) (string, error) {
	if root == nil || root.GetUID() == "" || root.GetDeletionTimestamp() != nil || root.GetName() != Name || root.GetGeneration() < 1 {
		return "", fmt.Errorf("missing platform identity")
	}
	spec, _ := root.Object["spec"].(document)
	if _, ok := spec["services"]; !ok {
		if spec["activation"] != nil {
			return "", nil
		}
		return "", fmt.Errorf("missing service selection")
	}
	digest, err := bundle.RootDigest(spec)
	if err != nil {
		return "", err
	}
	status, _ := root.Object["status"].(document)
	conditions, _, _ := unstructured.NestedSlice(root.Object, "status", "conditions")
	if root.GetAnnotations()[Binding] == "" || status["installationUID"] != root.GetAnnotations()[Binding] || status["rootUID"] != string(root.GetUID()) ||
		status["loadedGeneration"] != root.GetGeneration() || status["observedGeneration"] != root.GetGeneration() || status["loadedDigest"] != digest || len(conditions) != 1 {
		return "", fmt.Errorf("missing selection receipt")
	}
	c, _ := conditions[0].(document)
	if c["type"] != "Compiled" || c["status"] != "True" || c["observedGeneration"] != root.GetGeneration() {
		return "", fmt.Errorf("unverified selection")
	}
	return Epoch(root, digest), nil
}
