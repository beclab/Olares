package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/frameworkmesh"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

const (
	SecurityPolicySuffix       = "-jwt-authn"
	ApplicationExtAuthSuffix   = "-extauth"
	AutheliaBackendServiceName = "authelia-backend"
	EntryVerifyService         = frameworkmesh.EntryVerify
	EntryVerifyNamespace       = frameworkmesh.Namespace
	EntryVerifyPort            = int32(frameworkmesh.EntryVerifyPort)
	AutheliaVerifyPath         = "/api/verify"
	AutheliaBackendPort        = int32(9091)
	CallerJWTIssuer            = callerjwt.IssuerURL
	CallerJWTAudience          = "app-gateway-data"
	CallerJWTProviderName      = "caller-jwt"
	// Claim paths must match callerjwt nested JSON (Envoy treats '.' as path sep).
	CallerJWTViewerClaim      = callerjwt.ClaimViewer
	CallerJWTAppidClaim       = callerjwt.ClaimAppid
	CallerJWTClientAppidClaim = callerjwt.ClaimClientAppid
	// CallerJWTViewerHeader is filled from the verified JWT viewer claim after
	// gateway authn. Client-supplied X-CALLER-USER and X-BFL-USER are stripped
	// before authn. X-BFL-USER is not rewritten from the token.
	CallerJWTViewerHeader = "X-CALLER-USER"
	// CallerJWTAppidHeader and CallerJWTClientAppidHeader both map to
	// X-Caller-Appid: Shared tokens carry olares.caller.appid, ordinary
	// callers carry olares.caller.clientAppid; the claims stay mutually
	// exclusive so only one value is written per request.
	CallerJWTAppidHeader          = "X-Caller-Appid"
	CallerJWTClientAppidHeader    = "X-Caller-Appid"
	CallerJWTJWKSServiceName      = "caller-jwt-jwks"
	CallerJWTJWKSServiceNamespace = "os-framework"
	CallerJWTJWKSServicePort      = int32(443)
	CallerJWTJWKSURI              = callerjwt.JWKSURI
)

var securityPolicyGVK = schema.GroupVersionKind{
	Group:   "gateway.envoyproxy.io",
	Version: "v1alpha1",
	Kind:    "SecurityPolicy",
}

// securityPolicyName returns the SecurityPolicy object name for an SRR.
func securityPolicyName(srr *srrv1alpha1.SharedRouteRegistry) string {
	if isApplicationSRR(srr) {
		return srr.Name + ApplicationExtAuthSuffix
	}
	return srr.Name + SecurityPolicySuffix
}

func isApplicationSRR(srr *srrv1alpha1.SharedRouteRegistry) bool {
	return srr != nil && srr.Spec.EntranceClass == srrv1alpha1.EntranceClassApplication
}

func routeSecurityPolicy(srr *srrv1alpha1.SharedRouteRegistry, spec map[string]any) *unstructured.Unstructured {
	spec["targetRef"] = map[string]any{
		"group": "gateway.networking.k8s.io",
		"kind":  "HTTPRoute",
		"name":  httpRouteName(srr),
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": securityPolicyGVK.GroupVersion().String(),
		"kind":       securityPolicyGVK.Kind,
		"metadata": map[string]any{
			"name":      securityPolicyName(srr),
			"namespace": srr.Namespace,
			"labels":    map[string]any{ManagedByLabel: ManagedByValue, InstanceLabel: srr.Name},
		},
		"spec": spec,
	}}
}

// desiredSharedRouteSecurityPolicy builds JWT authn for a Shared HTTPRoute.
// After verification, the gateway copies olares.viewer → X-CALLER-USER and
// either olares.caller.appid or olares.caller.clientAppid → X-Caller-Appid
// (Shared vs ordinary callers; claims are mutually exclusive). A header is
// written only when that claim exists in the token; missing JWT is rejected.
func desiredSharedRouteSecurityPolicy(srr *srrv1alpha1.SharedRouteRegistry) *unstructured.Unstructured {
	return routeSecurityPolicy(srr, map[string]any{
		"jwt": map[string]any{
			"providers": []any{
				map[string]any{
					"name":      CallerJWTProviderName,
					"issuer":    CallerJWTIssuer,
					"audiences": []any{CallerJWTAudience},
					"extractFrom": map[string]any{
						"headers": []any{
							map[string]any{
								"name": callerjwt.CallerJWTHeaderName,
							},
						},
					},
					"claimToHeaders": []any{
						map[string]any{
							"claim":  CallerJWTViewerClaim,
							"header": CallerJWTViewerHeader,
						},
						map[string]any{
							"claim":  CallerJWTAppidClaim,
							"header": CallerJWTAppidHeader,
						},
						map[string]any{
							"claim":  CallerJWTClientAppidClaim,
							"header": CallerJWTClientAppidHeader,
						},
					},
					"remoteJWKS": map[string]any{
						"uri":           CallerJWTJWKSURI,
						"cacheDuration": "300s",
						"backendRefs": []any{
							map[string]any{
								"group":     "",
								"kind":      "Service",
								"name":      CallerJWTJWKSServiceName,
								"namespace": CallerJWTJWKSServiceNamespace,
								"port":      int64(CallerJWTJWKSServicePort),
								"weight":    int64(1),
							},
						},
					},
				},
			},
		},
	})
}

func srrAuthMode(srr *srrv1alpha1.SharedRouteRegistry) string {
	if srr == nil {
		return ""
	}
	if srr.Annotations != nil {
		if m := strings.TrimSpace(srr.Annotations[gateway.AnnotationAuthMode]); m != "" {
			return m
		}
	}
	if isApplicationSRR(srr) {
		return gateway.AuthModeExtAuth
	}
	return ""
}

func desiredRouteSecurityPolicy(srr *srrv1alpha1.SharedRouteRegistry) *unstructured.Unstructured {
	if isApplicationSRR(srr) {
		return desiredApplicationExtAuthSecurityPolicy(srr)
	}
	return desiredSharedRouteSecurityPolicy(srr)
}

func applySecurityPolicy(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	if srr == nil {
		return fmt.Errorf("srr is nil")
	}
	if isApplicationSRR(srr) && srrAuthMode(srr) == gateway.AuthModeNone {
		return deleteSecurityPolicy(ctx, c, srr)
	}
	desired := desiredRouteSecurityPolicy(srr)
	if desired == nil {
		return fmt.Errorf("application SRR %s/%s missing %s for Authelia ExtAuth", srr.Namespace, srr.Name, gateway.AnnotationExtAuthUser)
	}
	alternate := SecurityPolicySuffix
	if !isApplicationSRR(srr) {
		alternate = ApplicationExtAuthSuffix
	}
	old, err := ownedSecurityPolicy(ctx, c, srr, srr.Name+alternate)
	if err != nil {
		return err
	}
	current, err := ownedSecurityPolicy(ctx, c, srr, desired.GetName())
	if err != nil {
		return err
	}
	setOwnerSRR(desired, srr)
	if current == nil {
		err = c.Create(ctx, desired)
	} else {
		if current.GetDeletionTimestamp() != nil {
			return fmt.Errorf("waiting for replacement SecurityPolicy %s", client.ObjectKeyFromObject(current))
		}
		metaChanged := mergeSecurityPolicyMetadata(current, desired)
		if metav1.GetControllerOf(current) == nil {
			setOwnerSRR(current, srr)
			metaChanged = true
		}
		if metaChanged || !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"]) {
			current.Object["spec"] = desired.Object["spec"]
			err = c.Update(ctx, current)
		}
	}
	// Retain the existing protection if publishing the replacement failed.
	if err != nil {
		return err
	}
	return removeSecurityPolicy(ctx, c, old)
}

// desiredApplicationExtAuthSecurityPolicy checks the canonical Authelia endpoint.
func desiredApplicationExtAuthSecurityPolicy(srr *srrv1alpha1.SharedRouteRegistry) *unstructured.Unstructured {
	if !needsL4Authz(srr) {
		return nil
	}
	owner := entryTenant(srr)
	if owner == "" {
		return nil
	}
	authHTTP := map[string]any{
		// Until the matching tenant patch is programmed, this path is denied.
		"pathOverride": entryCheckPath(owner),
		// Only authenticated response headers may establish upstream identity.
		"headersToBackend": []any{"authorization", "proxy-authorization", "x-bfl-user", "remote-user", "remote-groups", "remote-name", "remote-email", "remote-access-token"},
		"backendRefs": []any{
			map[string]any{
				"group":     "",
				"kind":      "Service",
				"name":      EntryVerifyService,
				"namespace": EntryVerifyNamespace,
				"port":      int64(EntryVerifyPort),
				// Match API server defaulting so the live policy stays stable.
				"weight": int64(1),
			},
		},
	}
	headers := []any{"authorization", "cookie", "x-forwarded-for", "x-authorization", "accept", "x-original-url", "x-original-method"}
	return routeSecurityPolicy(srr, map[string]any{
		"extAuth": map[string]any{
			"failOpen":         false,
			"headersToExtAuth": headers,
			"http":             authHTTP,
		},
	})
}

func ownedSecurityPolicy(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry, name string) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(securityPolicyGVK)
	key := types.NamespacedName{Namespace: srr.Namespace, Name: name}
	if err := c.Get(ctx, key, obj); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	owner := metav1.GetControllerOf(obj)
	if owner != nil && owner.Kind == "SharedRouteRegistry" && owner.APIVersion == srrv1alpha1.GroupVersion.String() && owner.Name == srr.Name && owner.UID == srr.UID {
		return obj, nil
	}
	// Prior releases also produced resources with labels and a route target but no owner reference.
	if len(obj.GetOwnerReferences()) == 0 && obj.GetLabels()[ManagedByLabel] == ManagedByValue && obj.GetLabels()[InstanceLabel] == srr.Name {
		ref, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "targetRef")
		if ref["group"] == "gateway.networking.k8s.io" && ref["kind"] == "HTTPRoute" && ref["name"] == httpRouteName(srr) {
			return obj, nil
		}
	}
	return nil, fmt.Errorf("SecurityPolicy %s is not owned by SharedRouteRegistry %s", key, srr.Name)
}

func removeSecurityPolicy(ctx context.Context, c client.Client, obj *unstructured.Unstructured) error {
	if obj == nil {
		return nil
	}
	key := client.ObjectKeyFromObject(obj)
	uid, rv := obj.GetUID(), obj.GetResourceVersion()
	if err := c.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil {
		return client.IgnoreNotFound(err)
	}
	if err := c.Get(ctx, key, obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	return fmt.Errorf("waiting for SecurityPolicy %s to be removed", key)
}

func mergeSecurityPolicyMetadata(current, desired *unstructured.Unstructured) bool {
	changed := false
	labels := current.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	for _, k := range []string{ManagedByLabel, InstanceLabel} {
		if want := desired.GetLabels()[k]; want != "" && labels[k] != want {
			labels[k] = want
			changed = true
		}
	}
	current.SetLabels(labels)
	return changed
}

func deleteSecurityPolicy(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	if srr == nil {
		return nil
	}
	for _, suffix := range []string{SecurityPolicySuffix, ApplicationExtAuthSuffix} {
		obj, err := ownedSecurityPolicy(ctx, c, srr, srr.Name+suffix)
		if err != nil {
			return err
		}
		if err := removeSecurityPolicy(ctx, c, obj); err != nil {
			return err
		}
	}
	return nil
}

// SecurityPolicySpecForTest exposes the built spec for unit tests.
func SecurityPolicySpecForTest(srr *srrv1alpha1.SharedRouteRegistry) map[string]any {
	obj := desiredSharedRouteSecurityPolicy(srr)
	spec, _ := obj.Object["spec"].(map[string]any)
	return spec
}

// SecurityPolicyObjectMetaForTest exposes metadata for unit tests.
func SecurityPolicyObjectMetaForTest(srr *srrv1alpha1.SharedRouteRegistry) metav1.ObjectMeta {
	obj := desiredSharedRouteSecurityPolicy(srr)
	return metav1.ObjectMeta{
		Name:      obj.GetName(),
		Namespace: obj.GetNamespace(),
		Labels:    obj.GetLabels(),
	}
}

// ApplicationExtAuthSecurityPolicySpecForTest exposes ExtAuth policy for tests.
func ApplicationExtAuthSecurityPolicySpecForTest(srr *srrv1alpha1.SharedRouteRegistry) map[string]any {
	obj := desiredApplicationExtAuthSecurityPolicy(srr)
	if obj == nil {
		return nil
	}
	spec, _ := obj.Object["spec"].(map[string]any)
	return spec
}

// ApplicationExtAuthSecurityPolicyMetaForTest exposes ExtAuth metadata for tests.
func ApplicationExtAuthSecurityPolicyMetaForTest(srr *srrv1alpha1.SharedRouteRegistry) metav1.ObjectMeta {
	obj := desiredApplicationExtAuthSecurityPolicy(srr)
	if obj == nil {
		return metav1.ObjectMeta{}
	}
	return metav1.ObjectMeta{
		Name:      obj.GetName(),
		Namespace: obj.GetNamespace(),
		Labels:    obj.GetLabels(),
	}
}
