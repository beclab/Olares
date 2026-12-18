package meshtest

import (
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/fake"
	"strings"
	"testing"
)

type chartLookup struct{ dynamic.Interface }

func (c chartLookup) GetClientFor(version, kind string) (dynamic.NamespaceableResourceInterface, bool, error) {
	gv, err := schema.ParseGroupVersion(version)
	namespaced := true
	switch kind {
	case "Namespace", "ValidatingWebhookConfiguration", "ValidatingAdmissionPolicyBinding", "ValidatingAdmissionPolicy", "ApplicationManager":
		namespaced = false
	}
	resource := strings.ToLower(kind) + "s"
	if kind == "ValidatingAdmissionPolicy" {
		resource = "validatingadmissionpolicies"
	}
	return c.Resource(gv.WithResource(resource)), namespaced, err
}

func Bootstrap(t *testing.T, extra ...runtime.Object) chartLookup {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, core.AddToScheme(scheme))
	require.NoError(t, apps.AddToScheme(scheme))
	const controller = "olares-traffic-policy-controller"
	ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "os-app-access", UID: "pin", Labels: map[string]string{"access.olares.io/managed": "true", "pod-security.kubernetes.io/enforce": "restricted"}, Annotations: map[string]string{"access.olares.io/controller-owner": controller, "access.olares.io/executor-uid": "account"}}}
	account := &core.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: controller, Namespace: ns.Name, UID: "account", Annotations: map[string]string{"access.olares.io/controller-owner": controller, "access.olares.io/network-installation": "pin"}}}
	return chartLookup{fake.NewSimpleDynamicClient(scheme, append(extra, ns, account)...)}
}

func Lookup(t *testing.T, extra ...runtime.Object) chartLookup {
	t.Helper()
	status := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "traffic-policy-status", Namespace: "os-app-access", Annotations: map[string]string{"meta.helm.sh/release-name": "traffic-policy-controller", "meta.helm.sh/release-namespace": "os-app-access", "access.olares.io/network-installation": "pin"}}}
	return Bootstrap(t, append(extra, status)...)
}

func Entry(image string) *core.ConfigMap {
	return &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "olares-entry-release", Namespace: "os-framework", Annotations: map[string]string{"meta.helm.sh/release-name": "os-framework", "meta.helm.sh/release-namespace": "os-framework", "access.olares.io/installation": "pin"}}, Data: map[string]string{"proxyImage": image}}
}
