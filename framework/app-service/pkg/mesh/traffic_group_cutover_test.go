package mesh

import (
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestIncompleteCutoverPreservesObservedLegacyIngress(t *testing.T) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "user-system-alice", UID: "current"}}
	const legacy = `{"files-np":{"uid":"files","resourceVersion":"71"}}`
	const duplicate = `{"files-np":{"uid":"files","resourceVersion":"71"},"olares-namespace-files-ingress":null}`
	const baseline = `{"olares-traffic-group-default-deny":{"uid":"deny","resourceVersion":"12"}}`
	evidence := func(uid, old, replacements string) string {
		return fmt.Sprintf(`{"namespaceUID":%q,"trafficGroupCutover":{"legacyPolicies":%s,"replacementPolicies":%s}}`, uid, old, replacements)
	}
	for _, tc := range []struct{ name, record, wantError string }{
		{"no record for tenant", "", ""},
		{"invalid JSON", "{", "decode traffic-group cutover evidence"},
		{"namespace recreated", evidence("previous", legacy, baseline), "identify the namespace"},
		{"old and new names both recorded", evidence("current", duplicate, baseline), "outside the current namespace"},
		{"replacement not recorded", evidence("current", legacy, "{}"), "lacks replacement NetworkPolicy"},
		{"replacement absent", evidence("current", legacy, baseline), "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacy := &netv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{
				Namespace: ns.Name, Name: "files-np", UID: "files", ResourceVersion: "71",
			}}
			record := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Namespace: EgressReadinessConfig.Namespace, Name: EgressReadinessConfig.Name,
			}, Data: map[string]string{ns.Name: tc.record}}
			c := fake.NewClientBuilder().WithObjects(legacy, record).Build()
			retired, err := RetireTrafficGroupLegacyPolicies(t.Context(), c, c, ns, false)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("cutover returned %v, expected %q", err, tc.wantError)
			}
			var live netv1.NetworkPolicy
			if err := c.Get(t.Context(), client.ObjectKeyFromObject(legacy), &live); err != nil {
				t.Fatal(err)
			}
			if len(retired) != 0 || live.UID != legacy.UID || live.ResourceVersion != legacy.ResourceVersion {
				t.Fatalf("incomplete evidence changed legacy ingress: retired=%v, uid=%s, version=%s", retired, live.UID, live.ResourceVersion)
			}
		})
	}
}
