package helm

import (
	"context"
	"fmt"
	"time"

	authz "k8s.io/api/authorization/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

// WaitForReleaseAccess waits for the admission worker to bind the local
// Secret driver before reading a release or minting credentials.
func WaitForReleaseAccess(ctx context.Context, k kubernetes.Interface, name string) error {
	if name == "" {
		return fmt.Errorf("missing Helm namespace")
	}
	review := &authz.SelfSubjectAccessReview{Spec: authz.SelfSubjectAccessReviewSpec{
		ResourceAttributes: &authz.ResourceAttributes{Namespace: name, Resource: "secrets", Verb: "list"},
	}}
	err := wait.PollUntilContextTimeout(ctx, time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		result, err := k.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, meta.CreateOptions{})
		if err != nil {
			return false, err
		}
		allowed := result.Status.Allowed && !result.Status.Denied && result.Status.EvaluationError == ""
		if !allowed || name != "router-shared" {
			return allowed, nil
		}
		// The installer and Helm bindings are reconciled independently.
		token := &authz.SelfSubjectAccessReview{Spec: authz.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authz.ResourceAttributes{Namespace: name, Resource: "serviceaccounts", Subresource: "token", Name: "default", Verb: "create"},
		}}
		result, err = k.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, token, meta.CreateOptions{})
		if err != nil {
			return false, err
		}
		return result.Status.Allowed && !result.Status.Denied && result.Status.EvaluationError == "", nil
	})
	if err != nil {
		return fmt.Errorf("waiting for Helm access in %s: %w", name, err)
	}
	return nil
}
