package platform

import (
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/platform/bundle"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestReceiptTiedToWholeSelection(t *testing.T) {
	spec := document{"defaultDeny": true, "services": []any{document{"service": "files", "name": "files-v1", "uid": "files-uid", "digest": "sha256:" + strings.Repeat("a", 64)}}}
	digest, err := bundle.RootDigest(spec)
	if err != nil {
		t.Fatal(err)
	}
	o := policy("PlatformTrafficPolicy", "platform", spec)
	o.SetUID("root")
	o.SetGeneration(2)
	o.SetAnnotations(map[string]string{Binding: "install"})
	o.Object["status"] = document{"installationUID": "install", "rootUID": "root", "loadedGeneration": int64(2), "observedGeneration": int64(2), "loadedDigest": digest, "conditions": []any{document{"type": "Compiled", "status": "True", "observedGeneration": int64(2)}}}
	if current, err := CompiledEpoch(o); err != nil || current == "" || current != Epoch(o, digest) {
		t.Fatalf("invalid receipt %s, %v", current, err)
	}
	for _, change := range []func(*unstructured.Unstructured){
		func(x *unstructured.Unstructured) { x.SetUID("replacement") },
		func(x *unstructured.Unstructured) { x.SetGeneration(3) },
		func(x *unstructured.Unstructured) { x.SetAnnotations(map[string]string{Binding: "other"}) },
		func(x *unstructured.Unstructured) { x.Object["status"].(document)["loadedDigest"] = "old" },
		func(x *unstructured.Unstructured) {
			x.Object["status"].(document)["conditions"].([]any)[0].(document)["status"] = "False"
		},
		func(x *unstructured.Unstructured) {
			x.Object["spec"].(document)["services"].([]any)[0].(document)["uid"] = "other"
		},
	} {
		bad := o.DeepCopy()
		change(bad)
		if _, err = CompiledEpoch(bad); err == nil {
			t.Fatal("accepted a stale receipt")
		}
	}
}
