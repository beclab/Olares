package helm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	authz "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func TestWaitForReleaseAccess(t *testing.T) {
	const ns = "notes-alice"
	failed := errors.New("review unavailable")
	for _, tc := range []struct {
		name          string
		status        authz.SubjectAccessReviewStatus
		failure, want error
	}{
		{"granted", authz.SubjectAccessReviewStatus{Allowed: true}, nil, nil},
		{"undecided", authz.SubjectAccessReviewStatus{}, nil, context.DeadlineExceeded},
		{"denied", authz.SubjectAccessReviewStatus{Denied: true, Allowed: true}, nil, context.DeadlineExceeded},
		{"partial", authz.SubjectAccessReviewStatus{Allowed: true, EvaluationError: "unresolved"}, nil, context.DeadlineExceeded},
		{"unavailable", authz.SubjectAccessReviewStatus{}, failed, failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := fake.NewSimpleClientset()
			require.Error(t, WaitForReleaseAccess(t.Context(), k, ""))
			require.Empty(t, k.Actions())
			k.PrependReactor("create", "selfsubjectaccessreviews", func(a ktest.Action) (bool, runtime.Object, error) {
				review := a.(ktest.CreateAction).GetObject().(*authz.SelfSubjectAccessReview)
				require.Equal(t, &authz.ResourceAttributes{Namespace: ns, Resource: "secrets", Verb: "list"}, review.Spec.ResourceAttributes)
				return true, &authz.SelfSubjectAccessReview{Status: tc.status}, tc.failure
			})
			ctx, cancel := context.WithTimeout(t.Context(), 75*time.Millisecond)
			defer cancel()
			require.ErrorIs(t, WaitForReleaseAccess(ctx, k, ns), tc.want)
			require.Len(t, k.Actions(), 1)
		})
	}
}
