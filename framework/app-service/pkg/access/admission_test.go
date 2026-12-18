package access

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	admission "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestWriterIsolation(t *testing.T) {
	roles := WriterRoles()
	require.Len(t, roles, 2)
	guard := WriterGuard{}
	for _, role := range roles {
		require.Equal(t, Namespace, role.Namespace)
		guard[role.Name] = types.UID("uid-" + role.Name)
		for _, rule := range role.Rules {
			require.Equal(t, []string{Group}, rule.APIGroups)
			require.Subset(t, []string{"create", "update"}, rule.Verbs)
		}
	}
	for _, tc := range []struct {
		resource, kind, sub, writer, spec string
		op                                admission.Operation
	}{
		{"appcapabilitysets", "AppCapabilitySet", "status", Executor, "{}", admission.Update},
		{"appcapabilitysets", "AppCapabilitySet", "", "admin", "{}", admission.Create},
		{"appaccessrequests", "AppAccessRequest", "", Registrar, "{}", admission.Create},
		{"appaccessrequests", "AppAccessRequest", "status", Executor, "{}", admission.Update},
		{"appaccesspolicies", "AppAccessPolicy", "status", Executor, "{}", admission.Update},
		{"appaccesspolicies", "AppAccessPolicy", "", "admin", `{"system":{}}`, admission.Create},
		{"appaccesspolicies", "AppAccessPolicy", "", Executor, `{"requestRef":"r"}`, admission.Update},
		{"appaccesspolicies", "AppAccessPolicy", "", "", `{"requestRef":"r","system":{}}`, admission.Create},
		{"appaccesspolicies", "AppAccessPolicy", "", "", "{}", admission.Delete},
	} {
		req := admission.AdmissionRequest{Namespace: Namespace, Resource: metav1.GroupVersionResource{Group: Group, Version: Version, Resource: tc.resource}, SubResource: tc.sub, Operation: tc.op}
		req.Object.Raw = json.RawMessage(`{"apiVersion":"access.olares.io/v1alpha2","metadata":{"namespace":"os-app-access"},"kind":"` + tc.kind + `","spec":` + tc.spec + `}`)
		for actor, uid := range guard {
			req.UserInfo.Username = "system:serviceaccount:" + Namespace + ":" + actor
			req.UserInfo.UID = string(uid)
			if actor == tc.writer {
				require.NoError(t, guard.Check(req))
				foreign := req
				foreign.Namespace = "foreign"
				require.Error(t, guard.Check(foreign))
				require.Error(t, WriterGuard(nil).Check(req))
				if req.Operation == admission.Create {
					fake := req
					fake.Object.Raw = []byte(string(req.Object.Raw[:len(req.Object.Raw)-1]) + `,"status":{}}`)
					require.ErrorContains(t, guard.Check(fake), "status subresource")
				}
			} else {
				require.Error(t, guard.Check(req))
			}
			req.UserInfo.UID = "replaced"
			require.Error(t, guard.Check(req))
		}
		for _, old := range []string{"access-approver", "access-issuer"} {
			req.UserInfo.Username = "system:serviceaccount:" + Namespace + ":" + old
			req.UserInfo.UID = string(guard[Executor])
			req.UserInfo.Groups = []string{"system:masters"}
			require.Error(t, guard.Check(req))
		}
		req.Namespace = "other"
		require.Error(t, guard.Check(req))
	}
}

func TestReservedWorkload(t *testing.T) {
	receiver, live := receiverFixture()
	w := ReservedWorkload{Instance: receiver.Instance, Selector: receiver.Selector}
	fence := Fence{UID: receiver.NamespaceUID, Workloads: []ReservedWorkload{w}}
	p := live.Pods[0]
	got, ok := fence.reserved(&p)
	require.True(t, ok)
	require.Equal(t, &w, got)

	p.Namespace = "other"
	_, ok = fence.reserved(&p)
	require.False(t, ok)
	p.Namespace = receiver.Namespace
	delete(p.Labels, "tier")
	_, ok = fence.reserved(&p)
	require.False(t, ok)
	p.Spec.ServiceAccountName = "ordinary"
	got, ok = fence.reserved(&p)
	require.True(t, ok)
	require.Nil(t, got)
	p.Labels["tier"] = receiver.Selector["tier"]
	_, ok = fence.reserved(&p)
	require.False(t, ok)
}
