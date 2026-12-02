package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	gatewaytimeout "github.com/beclab/Olares/framework/app-service/pkg/gateway/timeout"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

const (
	ManagedByLabel             = "app.kubernetes.io/managed-by"
	ManagedByValue             = "app-service"
	RouteControlComponentLabel = "app.kubernetes.io/component"
	RouteControlComponentValue = "route-control"
	InstanceLabel              = "app.kubernetes.io/instance"
	TimeoutFloorAnnotation     = "app-service.olares.com/timeout-floor"
	NetworkPolicyName          = "app-gateway-shared-ingress-np"
	defaultGatewayNS           = "os-gateway"
	defaultGatewayName         = "app-gateway"
	defaultGatewaySectN        = "https"
	sharedGatewaySectN         = "http"
	ConditionReady             = "Ready"
	ReasonGatewayMode          = "GatewayMode"
	ReasonDirectMode           = "DirectMode"
	ReasonReconciled           = "Reconciled"
	// L4 uses this reason to identify a verified Desktop authorizer.
	ReasonDesktopEntryAuthorizationReady = "DesktopEntryAuthorizationReady"
	ReasonBackendMissing                 = "BackendServiceMissing"
	ReasonInvalidSpec                    = "InvalidSpec"
	ReasonRouteApplyFailed               = "RouteApplyFailed"
)

// GatewayRef selects the parent Gateway for every HTTPRoute written by
// app-service route control. Zero value uses app-gateway/app-gateway/https.
type GatewayRef struct {
	GatewayNamespace string
	GatewayName      string
	GatewaySection   string
}

func (g GatewayRef) gatewayNamespace() string {
	if g.GatewayNamespace != "" {
		return g.GatewayNamespace
	}
	return defaultGatewayNS
}

func (g GatewayRef) gatewayName() string {
	if g.GatewayName != "" {
		return g.GatewayName
	}
	return defaultGatewayName
}

func (g GatewayRef) gatewaySection() string {
	if g.GatewaySection != "" {
		return g.GatewaySection
	}
	return defaultGatewaySectN
}

const l4MTLSGatewaySectN = "l4-mtls"

func gatewaySectionForSRR(gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) (string, bool) {
	if gw.GatewaySection != "" {
		return gw.GatewaySection, true
	}
	if srr == nil {
		return defaultGatewaySectN, true
	}
	switch srr.Spec.EntranceClass {
	case "", srrv1alpha1.EntranceClassShared:
		return sharedGatewaySectN, true
	default:
		return "", false
	}
}

// Protected browser routes trust original request metadata only from L4 Entry.
// Shared and explicitly unauthenticated routes keep their other listeners.
func parentRefsForSRR(gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) []any {
	base := map[string]any{
		"group":     "gateway.networking.k8s.io",
		"kind":      "Gateway",
		"namespace": gw.gatewayNamespace(),
		"name":      gw.gatewayName(),
	}
	l4Ref := copyAnyStringMap(base)
	l4Ref["sectionName"] = l4MTLSGatewaySectN
	if isMainSystemEntry(srr) || needsL4Authz(srr) {
		return []any{l4Ref}
	}
	var refs []any
	if section, ok := gatewaySectionForSRR(gw, srr); ok {
		ref := copyAnyStringMap(base)
		ref["sectionName"] = section
		refs = append(refs, ref)
	} else {
		// Application class: https listener + l4-mtls for L4 edge forward.
		httpsRef := copyAnyStringMap(base)
		httpsRef["sectionName"] = defaultGatewaySectN
		refs = append(refs, httpsRef)
	}
	return append(refs, l4Ref)
}

func copyAnyStringMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ReconcileResult is written onto SRR.status after a reconcile pass.
type ReconcileResult struct {
	Status        metav1.ConditionStatus
	Reason        string
	Message       string
	HTTPRouteName string
}

// ReconcileSharedRoute applies the HTTPRoute (and companion NetworkPolicy +
// ReferenceGrant + Linkerd mesh inject) for one SRR.
//
//   - routeMode=direct  -> remove route objects, Ready=True/DirectMode
//   - routeMode=gateway -> ensure HTTPRoute + NetworkPolicy + mesh inject, Ready per outcome
func ReconcileSharedRoute(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) (ReconcileResult, error) {
	if srr == nil {
		return ReconcileResult{}, fmt.Errorf("srr is nil")
	}
	if isSystemDesktopRoute(srr) && srr.Spec.RouteMode == srrv1alpha1.RouteModeDirect {
		return routeUnavailable(ctx, c, gw, srr, ReasonInvalidSpec, "Desktop Entry requires gateway authorization", nil)
	}
	switch srr.Spec.RouteMode {
	case srrv1alpha1.RouteModeDirect:
		if err := reconcileL4AuthzRoute(ctx, c, gw, srr, false); err != nil {
			return ReconcileResult{}, err
		}
		if err := deleteHTTPRoute(ctx, c, srr); err != nil {
			return ReconcileResult{}, fmt.Errorf("delete HTTPRoute: %w", err)
		}
		if err := pruneMeshTransport(ctx, c, client.ObjectKeyFromObject(srr), nil); err != nil {
			return ReconcileResult{}, fmt.Errorf("withdraw route transport NetworkPolicies: %w", err)
		}
		if err := deleteNetworkPolicy(ctx, c, srr); err != nil {
			return ReconcileResult{}, fmt.Errorf("delete NetworkPolicy: %w", err)
		}
		if err := deleteReferenceGrant(ctx, c, srr); err != nil {
			return ReconcileResult{}, fmt.Errorf("delete ReferenceGrant: %w", err)
		}
		if err := reconcileSettingsSaveGrant(ctx, c, client.ObjectKeyFromObject(srr), false); err != nil {
			return ReconcileResult{}, fmt.Errorf("withdraw Settings save ReferenceGrant: %w", err)
		}
		if err := deleteSecurityPolicy(ctx, c, srr); err != nil {
			return ReconcileResult{}, fmt.Errorf("delete SecurityPolicy: %w", err)
		}
		if err := deleteJWKSReferenceGrant(ctx, c, srr); err != nil {
			return ReconcileResult{}, fmt.Errorf("delete JWKS ReferenceGrant: %w", err)
		}
		disableNS := srr.Spec.Upstream.ServiceNamespace
		if disableNS == "" {
			disableNS = srr.Namespace
		}
		if err := ensureSharedNamespaceLinkerdInject(ctx, c, disableNS, false); err != nil {
			return ReconcileResult{}, fmt.Errorf("disable shared namespace linkerd inject: %w", err)
		}
		return ReconcileResult{
			Status:  metav1.ConditionTrue,
			Reason:  ReasonDirectMode,
			Message: "Direct mode: HTTPRoute and NetworkPolicy removed.",
		}, nil
	case "", srrv1alpha1.RouteModeGateway:
		return reconcileGatewayMode(ctx, c, gw, srr)
	default:
		return routeUnavailable(ctx, c, gw, srr, ReasonInvalidSpec, fmt.Sprintf("unknown routeMode %q", srr.Spec.RouteMode), nil)
	}
}

func isMainSystemEntry(srr *srrv1alpha1.SharedRouteRegistry) bool {
	if srr == nil {
		return false
	}
	owner := strings.TrimSpace(srr.Annotations[gateway.AnnotationExtAuthUser])
	return owner != "" && srr.Namespace == "user-space-"+owner &&
		(srr.Name == gateway.SystemPlaneSRRName("auth") || srr.Name == gateway.SystemPlaneSRRName("desktop")) &&
		srr.Labels[ManagedByLabel] == ManagedByValue &&
		srr.Labels[gateway.LabelSystemPlane] == gateway.LabelSystemPlaneValue &&
		srr.Labels[InstanceLabel] == gateway.SystemPlaneInstance &&
		isApplicationSRR(srr)
}

func isSystemLoginRoute(srr *srrv1alpha1.SharedRouteRegistry) bool {
	return isMainSystemEntry(srr) && srr.Name == gateway.SystemPlaneSRRName("auth") &&
		srrAuthMode(srr) == gateway.AuthModeNone && srr.Spec.Upstream.ServiceNamespace == "" &&
		srr.Spec.Upstream.ServiceName == "authelia-svc" && srr.Spec.Upstream.Port == 80
}

func isSystemDesktopRoute(srr *srrv1alpha1.SharedRouteRegistry) bool {
	return isMainSystemEntry(srr) && srr.Name == gateway.SystemPlaneSRRName("desktop")
}

func reconcileGatewayMode(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) (ReconcileResult, error) {
	if isSystemDesktopRoute(srr) && srrAuthMode(srr) != gateway.AuthModeExtAuth {
		return routeUnavailable(ctx, c, gw, srr, ReasonInvalidSpec, "Desktop Entry requires external authorization", nil)
	}
	if isApplicationSRR(srr) && !needsL4Authz(srr) && srrAuthMode(srr) != gateway.AuthModeNone {
		return routeUnavailable(ctx, c, gw, srr, ReasonInvalidSpec, "unsupported application authorization mode", nil)
	}
	if err := validateL4AuthzAuthorities(ctx, c, srr); err != nil {
		return waitForHTTPRouteMesh(ctx, c, gw, srr, err)
	}
	if len(srr.Spec.HostPatterns) == 0 || srr.Spec.Upstream.ServiceName == "" {
		return routeUnavailable(ctx, c, gw, srr, ReasonInvalidSpec, "hostPatterns or upstream.serviceName missing", nil)
	}

	bootstrap, err := systemLoginTransport(ctx, c, srr)
	if err != nil {
		return waitForHTTPRouteMesh(ctx, c, gw, srr, err)
	}
	keep, err := upsertMeshTransports(ctx, c, client.ObjectKeyFromObject(srr), bootstrap)
	if err != nil {
		return waitForHTTPRouteMesh(ctx, c, gw, srr, err)
	}
	wait := func(err error) (ReconcileResult, error) {
		return routeUnavailable(ctx, c, gw, srr, ReasonAwaitingDataPlane, err.Error(), keep)
	}

	upstreamNS := srr.Spec.Upstream.ServiceNamespace
	if upstreamNS == "" {
		upstreamNS = srr.Namespace
	}

	svc := &corev1.Service{}
	if err := c.Get(ctx, types.NamespacedName{Namespace: upstreamNS, Name: srr.Spec.Upstream.ServiceName}, svc); err != nil {
		if apierrors.IsNotFound(err) {
			if len(keep) > 0 {
				return wait(err)
			}
			return routeUnavailable(ctx, c, gw, srr, ReasonBackendMissing,
				fmt.Sprintf("backend Service %s/%s not found", upstreamNS, srr.Spec.Upstream.ServiceName), keep)
		}
		return ReconcileResult{}, fmt.Errorf("get backend Service: %w", err)
	}

	port, err := resolveServicePort(svc, srr.Spec.Upstream)
	if err != nil {
		return routeUnavailable(ctx, c, gw, srr, ReasonInvalidSpec, err.Error(), keep)
	}

	if err := applyReferenceGrant(ctx, c, srr, upstreamNS, srr.Spec.Upstream.ServiceName); err != nil {
		return ReconcileResult{}, fmt.Errorf("apply ReferenceGrant: %w", err)
	}
	injectNS := networkPolicyNamespace(srr, svc)
	if err := ensureSharedNamespaceLinkerdInject(ctx, c, injectNS, true); err != nil {
		return ReconcileResult{}, fmt.Errorf("enable shared namespace linkerd inject: %w", err)
	}
	if needsL4Authz(srr) {
		ready, err := entryAuthMigrationReady(ctx, c, gw, srr)
		if err != nil {
			return ReconcileResult{}, fmt.Errorf("restrict application authorization to Entry mTLS: %w", err)
		}
		if !ready {
			return ReconcileResult{Status: metav1.ConditionFalse, Reason: ReasonAwaitingDataPlane,
				Message: "HTTPRoute is moving to the Entry mTLS listener before its authorization policy is updated"}, nil
		}
	}
	if err := applySecurityPolicy(ctx, c, srr); err != nil {
		return ReconcileResult{}, fmt.Errorf("apply SecurityPolicy: %w", err)
	}
	if err := applyJWKSReferenceGrant(ctx, c, srr); err != nil {
		return ReconcileResult{}, fmt.Errorf("apply JWKS ReferenceGrant: %w", err)
	}
	if err := httpRouteMeshDependenciesReady(ctx, c, upstreamNS, srr); err != nil {
		return wait(err)
	}
	var settingsBackend *meshTransportBackend
	if isSettingsSaveEntrance(gw, srr) {
		settingsBackend, err = readySettingsSaveBackend(ctx, c)
		if err != nil {
			klog.Warningf("Settings save backend is not ready: %v", err)
		}
	}
	if err := reconcileSettingsSaveGrant(ctx, c, client.ObjectKeyFromObject(srr), settingsBackend != nil); err != nil {
		klog.Warningf("Could not reconcile Settings save ReferenceGrant: %v", err)
		settingsBackend = nil
	}
	if err := applyMeshTransport(ctx, c, gw, srr, svc, port, keep, settingsBackend); err != nil {
		return wait(err)
	}
	if err := removeLegacyGatewayIngress(ctx, c, upstreamNS); err != nil {
		return wait(fmt.Errorf("remove legacy gateway ingress: %w", err))
	}
	if err := reconcileL4AuthzRoute(ctx, c, gw, srr, needsL4Authz(srr)); err != nil {
		return ReconcileResult{}, fmt.Errorf("reconcile L4 authorization route: %w", err)
	}
	// Attach dependencies before making the route available to the data plane.
	routeName, err := applyHTTPRoute(ctx, c, gw, srr, port, settingsBackend != nil)
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("apply HTTPRoute: %w", err)
	}
	return ReconcileResult{
		Status:        metav1.ConditionTrue,
		Reason:        ReasonReconciled,
		Message:       "HTTPRoute and NetworkPolicy reconciled",
		HTTPRouteName: routeName,
	}, nil
}

// Keep the route policy during the transition. Use L4 metadata after the
// gateway observes the Entry-only route generation.
func entryAuthMigrationReady(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry) (bool, error) {
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(ctx, client.ObjectKey{Namespace: srr.Namespace, Name: httpRouteName(srr)}, route); err != nil {
		return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
	}
	parents, _, err := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if err != nil {
		return false, err
	}
	if desired := parentRefsForSRR(gw, srr); !reflect.DeepEqual(parents, desired) {
		owner := metav1.GetControllerOf(route)
		if owner == nil || owner.Kind != "SharedRouteRegistry" || owner.UID != srr.UID {
			return false, fmt.Errorf("HTTPRoute %s/%s is not owned by SharedRouteRegistry %s", route.GetNamespace(), route.GetName(), srr.Name)
		}
		if err := unstructured.SetNestedSlice(route.Object, desired, "spec", "parentRefs"); err != nil {
			return false, err
		}
		return false, c.Update(ctx, route)
	}
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(securityPolicyGVK)
	if err := c.Get(ctx, client.ObjectKey{Namespace: srr.Namespace, Name: securityPolicyName(srr)}, policy); client.IgnoreNotFound(err) != nil {
		return false, err
	}
	path, _, err := unstructured.NestedString(policy.Object, "spec", "extAuth", "http", "pathOverride")
	return err == nil && (path == AutheliaVerifyPath || entryParentReady(route, gw)), err
}

func waitForHTTPRouteMesh(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry, cause error) (ReconcileResult, error) {
	return routeUnavailable(ctx, c, gw, srr, ReasonAwaitingDataPlane, cause.Error(), nil)
}

func routeUnavailable(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry, reason, message string, keep map[client.ObjectKey]bool) (ReconcileResult, error) {
	if err := reconcileL4AuthzRoute(ctx, c, gw, srr, false); err != nil {
		return ReconcileResult{}, fmt.Errorf("withdraw L4 authorization route: %w", err)
	}
	if err := withdrawUnreadyHTTPRoute(ctx, c, srr); err != nil {
		return ReconcileResult{}, fmt.Errorf("withdraw HTTPRoute for unverified mesh endpoints: %w", err)
	}
	if err := pruneMeshTransport(ctx, c, client.ObjectKeyFromObject(srr), keep); err != nil {
		return ReconcileResult{}, fmt.Errorf("withdraw route transport NetworkPolicies: %w", err)
	}
	if err := reconcileSettingsSaveGrant(ctx, c, client.ObjectKeyFromObject(srr), false); err != nil {
		return ReconcileResult{}, fmt.Errorf("withdraw Settings save ReferenceGrant: %w", err)
	}
	return ReconcileResult{Status: metav1.ConditionFalse, Reason: reason, Message: message}, nil
}

func resolveServicePort(svc *corev1.Service, ref srrv1alpha1.UpstreamRef) (int32, error) {
	if ref.Port > 0 {
		for _, p := range svc.Spec.Ports {
			if p.Port == ref.Port {
				return p.Port, nil
			}
		}
		return 0, fmt.Errorf("service %s/%s has no port %d", svc.Namespace, svc.Name, ref.Port)
	}
	if ref.PortName != "" {
		for _, p := range svc.Spec.Ports {
			if p.Name == ref.PortName {
				return p.Port, nil
			}
		}
		return 0, fmt.Errorf("service %s/%s has no portName %q", svc.Namespace, svc.Name, ref.PortName)
	}
	for _, p := range svc.Spec.Ports {
		if p.Protocol == "" || p.Protocol == corev1.ProtocolTCP {
			return p.Port, nil
		}
	}
	return 0, fmt.Errorf("service %s/%s has no usable TCP port", svc.Namespace, svc.Name)
}

func applyHTTPRoute(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry, port int32, settingsSaveReady bool) (string, error) {
	name := httpRouteName(srr)
	hosts := HTTPRouteHostnames(srr.Spec.HostPatterns)
	headerMatches := HTTPRouteHostHeaderMatches(srr.Spec.HostPatterns)
	if len(hosts) == 0 {
		return "", fmt.Errorf("hostPatterns produced no usable hostnames: %v", srr.Spec.HostPatterns)
	}

	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	getErr := c.Get(ctx, types.NamespacedName{Namespace: srr.Namespace, Name: name}, current)
	egConfigured := probeExternalSharedRouteTimeout(ctx, c, gw, srr, current, getErr)
	effective, err := gatewaytimeout.EffectiveResponseTimeout(gatewaytimeout.DefaultTimeout(), nil, egConfigured)
	if err != nil {
		klog.Warningf("effective timeout fell back to %q for srr=%s/%s: %v", effective, srr.Namespace, srr.Name, err)
	}

	parentRefs := parentRefsForSRR(gw, srr)
	backendRef := map[string]any{
		"group":     "",
		"kind":      "Service",
		"name":      srr.Spec.Upstream.ServiceName,
		"namespace": srr.Namespace,
		"port":      int64(port),
		"weight":    int64(1),
	}
	if ns := srr.Spec.Upstream.ServiceNamespace; ns != "" && ns != srr.Namespace {
		backendRef["namespace"] = ns
	}

	matches := []any{}
	if len(headerMatches) == 0 {
		matches = append(matches, map[string]any{
			"path": map[string]any{"type": "PathPrefix", "value": "/"},
		})
	} else {
		for _, hm := range headerMatches {
			matches = append(matches, map[string]any{
				"path":    map[string]any{"type": "PathPrefix", "value": "/"},
				"headers": []any{hm},
			})
		}
	}
	headerMod := map[string]any{
		"remove": []any{callerjwt.CallerJWTHeaderName},
	}
	if stamp := stampedBFLUser(srr); stamp != "" {
		headerMod["set"] = []any{
			map[string]any{"name": "X-BFL-USER", "value": stamp},
		}
	}
	rule := map[string]any{
		"matches":     matches,
		"backendRefs": []any{backendRef},
		"timeouts": map[string]any{
			"backendRequest": effective,
			"request":        effective,
		},
		"filters": []any{
			map[string]any{
				"type":                  "RequestHeaderModifier",
				"requestHeaderModifier": headerMod,
			},
		},
	}
	rules := []any{rule}
	if isSettingsSaveEntrance(gw, srr) {
		rules = append([]any{settingsSaveRule(rule, settingsSaveReady)}, rules...)
	}
	desired := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":      name,
			"namespace": srr.Namespace,
			"labels": map[string]any{
				ManagedByLabel: ManagedByValue,
				InstanceLabel:  srr.Name,
			},
		},
		"spec": map[string]any{
			"parentRefs": parentRefs,
			"hostnames":  hosts,
			"rules":      rules,
		},
	}}
	setOwnerSRR(desired, srr)

	switch {
	case apierrors.IsNotFound(getErr):
		applyTimeoutFloorAnnotation(desired, current, getErr)
		if err := c.Create(ctx, desired); err != nil {
			return "", err
		}
		return name, nil
	case getErr != nil:
		return "", getErr
	}
	specChanged := !reflect.DeepEqual(current.Object["spec"], desired.Object["spec"])
	prevFloor := strings.TrimSpace(current.GetAnnotations()[TimeoutFloorAnnotation])
	applyTimeoutFloorAnnotation(current, current, getErr)
	metaChanged := mergeHTTPRouteMetadataForUpdate(current, desired)
	annChanged := strings.TrimSpace(current.GetAnnotations()[TimeoutFloorAnnotation]) != prevFloor
	if specChanged {
		current.Object["spec"] = desired.Object["spec"]
	}
	if specChanged || metaChanged || annChanged {
		if err := c.Update(ctx, current); err != nil {
			return "", err
		}
	}
	return name, nil
}

func probeExternalSharedRouteTimeout(ctx context.Context, c client.Client, gw GatewayRef, srr *srrv1alpha1.SharedRouteRegistry, current *unstructured.Unstructured, getErr error) time.Duration {
	_ = gw
	var floor time.Duration

	if current != nil && getErr == nil {
		if ann := strings.TrimSpace(current.GetAnnotations()[TimeoutFloorAnnotation]); ann != "" {
			d, err := gatewaytimeout.ParseSeconds(ann)
			if err != nil {
				klog.Warningf("parse annotation %s=%q failed for srr=%s/%s: %v", TimeoutFloorAnnotation, ann, srr.Namespace, srr.Name, err)
			} else if err := gatewaytimeout.ValidateResponseTimeout(d); err != nil {
				klog.Warningf("invalid annotation %s=%q for srr=%s/%s: %v", TimeoutFloorAnnotation, ann, srr.Namespace, srr.Name, err)
			} else if d > floor {
				floor = d
			}
		}

		labels := current.GetLabels()
		if labels[ManagedByLabel] != ManagedByValue {
			probed, err := extractRouteTimeoutFloor(current)
			if err != nil {
				klog.Warningf("probe current route timeout failed for srr=%s/%s: %v", srr.Namespace, srr.Name, err)
			} else if probed > floor {
				floor = probed
			}
		}
	}

	btpFloor, err := probeBTPTargetRouteTimeout(ctx, c, srr)
	if err != nil {
		klog.Warningf("probe BTP failed for srr=%s/%s: %v", srr.Namespace, srr.Name, err)
	} else if btpFloor > floor {
		floor = btpFloor
	}

	return floor
}

func probeBTPTargetRouteTimeout(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) (time.Duration, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.envoyproxy.io", Version: "v1alpha1", Kind: "BackendTrafficPolicyList"})
	if err := c.List(ctx, list, client.InNamespace(srr.Namespace)); err != nil {
		return 0, err
	}

	var floor time.Duration
	for i := range list.Items {
		item := &list.Items[i]
		group, _, err := unstructured.NestedString(item.Object, "spec", "targetRef", "group")
		if err != nil {
			klog.Warningf("read BackendTrafficPolicy targetRef.group failed for srr=%s/%s: %v", srr.Namespace, srr.Name, err)
			continue
		}
		kind, _, err := unstructured.NestedString(item.Object, "spec", "targetRef", "kind")
		if err != nil {
			klog.Warningf("read BackendTrafficPolicy targetRef.kind failed for srr=%s/%s: %v", srr.Namespace, srr.Name, err)
			continue
		}
		name, _, err := unstructured.NestedString(item.Object, "spec", "targetRef", "name")
		if err != nil {
			klog.Warningf("read BackendTrafficPolicy targetRef.name failed for srr=%s/%s: %v", srr.Namespace, srr.Name, err)
			continue
		}
		if group != "gateway.networking.k8s.io" || kind != "HTTPRoute" || name != httpRouteName(srr) {
			continue
		}
		raw, found, err := unstructured.NestedString(item.Object, "spec", "timeout", "http", "requestTimeout")
		if err != nil {
			klog.Warningf("read BackendTrafficPolicy requestTimeout failed for srr=%s/%s: %v", srr.Namespace, srr.Name, err)
			continue
		}
		if !found || raw == "" {
			continue
		}
		d, err := gatewaytimeout.ParseSeconds(raw)
		if err != nil {
			klog.Warningf("parse BackendTrafficPolicy requestTimeout=%q failed for srr=%s/%s: %v", raw, srr.Namespace, srr.Name, err)
			continue
		}
		if err := gatewaytimeout.ValidateResponseTimeout(d); err != nil {
			klog.Warningf("invalid BackendTrafficPolicy requestTimeout=%q for srr=%s/%s: %v", raw, srr.Namespace, srr.Name, err)
			continue
		}
		if d > floor {
			floor = d
		}
	}
	return floor, nil
}

func applyTimeoutFloorAnnotation(target, current *unstructured.Unstructured, getErr error) string {
	if target == nil {
		return ""
	}
	ann := target.GetAnnotations()
	if ann == nil {
		ann = map[string]string{}
	}

	if getErr == nil && current != nil {
		labels := current.GetLabels()
		wasManaged := labels[ManagedByLabel] == ManagedByValue
		if !wasManaged {
			routeFloor, err := extractRouteTimeoutFloor(current)
			if err != nil {
				klog.Warningf("probe route floor for annotation failed for route=%s/%s: %v", current.GetNamespace(), current.GetName(), err)
			} else if routeFloor > gatewaytimeout.DefaultTimeout() {
				formatted, err := gatewaytimeout.FormatSeconds(routeFloor)
				if err != nil {
					klog.Warningf("format route floor for annotation failed for route=%s/%s: %v", current.GetNamespace(), current.GetName(), err)
				} else {
					ann[TimeoutFloorAnnotation] = formatted
					target.SetAnnotations(ann)
					return formatted
				}
			}
		} else if existing := strings.TrimSpace(current.GetAnnotations()[TimeoutFloorAnnotation]); existing != "" {
			ann[TimeoutFloorAnnotation] = existing
			target.SetAnnotations(ann)
			return existing
		}
	}

	if existing := strings.TrimSpace(ann[TimeoutFloorAnnotation]); existing != "" {
		ann[TimeoutFloorAnnotation] = existing
		target.SetAnnotations(ann)
		return existing
	}
	return ""
}

func mergeHTTPRouteMetadataForUpdate(current, desired *unstructured.Unstructured) bool {
	changed := false
	labels := current.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	desiredLabels := desired.GetLabels()
	for _, k := range []string{ManagedByLabel, InstanceLabel} {
		if want := desiredLabels[k]; want != "" && labels[k] != want {
			labels[k] = want
			changed = true
		}
	}
	current.SetLabels(labels)
	return changed
}

func extractRouteTimeoutFloor(route *unstructured.Unstructured) (time.Duration, error) {
	rules, found, err := unstructured.NestedSlice(route.Object, "spec", "rules")
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, nil
	}
	var floor time.Duration
	for _, rawRule := range rules {
		ruleMap, ok := rawRule.(map[string]any)
		if !ok {
			return 0, fmt.Errorf("rule has unexpected type %T", rawRule)
		}
		timeoutsRaw, ok := ruleMap["timeouts"]
		if !ok || timeoutsRaw == nil {
			continue
		}
		timeoutsMap, ok := timeoutsRaw.(map[string]any)
		if !ok {
			return 0, fmt.Errorf("timeouts has unexpected type %T", timeoutsRaw)
		}
		for _, key := range []string{"backendRequest", "request"} {
			val, ok := timeoutsMap[key]
			if !ok || val == nil {
				continue
			}
			timeoutStr, ok := val.(string)
			if !ok {
				return 0, fmt.Errorf("timeouts.%s has unexpected type %T", key, val)
			}
			d, err := gatewaytimeout.ParseSeconds(timeoutStr)
			if err != nil {
				return 0, fmt.Errorf("parse timeouts.%s=%q: %w", key, timeoutStr, err)
			}
			if err := gatewaytimeout.ValidateResponseTimeout(d); err != nil {
				return 0, fmt.Errorf("invalid timeouts.%s=%q: %w", key, timeoutStr, err)
			}
			if d > floor {
				floor = d
			}
		}
	}
	return floor, nil
}

// withdrawUnreadyHTTPRoute only removes the route owned by this registry.
func withdrawUnreadyHTTPRoute(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	if err := c.Get(ctx, types.NamespacedName{Namespace: srr.Namespace, Name: httpRouteName(srr)}, obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	owner := metav1.GetControllerOf(obj)
	if owner == nil || owner.Kind != "SharedRouteRegistry" || owner.UID != srr.UID {
		return fmt.Errorf("HTTPRoute %s/%s is not owned by SharedRouteRegistry %s", obj.GetNamespace(), obj.GetName(), srr.Name)
	}
	uid, version := obj.GetUID(), obj.GetResourceVersion()
	return client.IgnoreNotFound(c.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &version}))
}

func deleteHTTPRoute(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	obj.SetName(httpRouteName(srr))
	obj.SetNamespace(srr.Namespace)
	if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// networkPolicyNamespace is the namespace where the ingress NetworkPolicy must
// live. It follows the backend Service (upstream).
func networkPolicyNamespace(srr *srrv1alpha1.SharedRouteRegistry, svc *corev1.Service) string {
	if svc != nil && svc.Namespace != "" {
		return svc.Namespace
	}
	if ns := srr.Spec.Upstream.ServiceNamespace; ns != "" {
		return ns
	}
	return srr.Namespace
}

// networkPolicyNamespacesToClean returns namespaces that may hold a gateway NP
// for this SRR (upstream plus the SRR namespace after cross-ns placement).
func networkPolicyNamespacesToClean(srr *srrv1alpha1.SharedRouteRegistry) []string {
	upstream := srr.Spec.Upstream.ServiceNamespace
	if upstream == "" {
		upstream = srr.Namespace
	}
	if upstream == srr.Namespace {
		return []string{upstream}
	}
	return []string{upstream, srr.Namespace}
}

// removeLegacyGatewayIngress completes the transition to verified
// per-route transport policies.
func removeLegacyGatewayIngress(ctx context.Context, c client.Client, namespace string) error {
	var policy networkingv1.NetworkPolicy
	key := client.ObjectKey{Namespace: namespace, Name: NetworkPolicyName}
	if err := c.Get(ctx, key, &policy); err != nil {
		return client.IgnoreNotFound(err)
	}
	if policy.Labels[ManagedByLabel] != ManagedByValue ||
		policy.Labels[RouteControlComponentLabel] != RouteControlComponentValue {
		return fmt.Errorf("legacy gateway NetworkPolicy %s has another owner", key)
	}
	return client.IgnoreNotFound(c.Delete(ctx, &policy, client.Preconditions{UID: &policy.UID, ResourceVersion: &policy.ResourceVersion}))
}

// deleteNetworkPolicy removes the per-NS shared ingress NP only when no other
// gateway-mode SRR still targets the same upstream namespace.
func deleteNetworkPolicy(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry) error {
	for _, ns := range networkPolicyNamespacesToClean(srr) {
		stillNeeded, err := hasOtherGatewayModeSRRForUpstream(ctx, c, srr, ns)
		if err != nil {
			return err
		}
		if stillNeeded {
			continue
		}
		obj := &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      NetworkPolicyName,
				Namespace: ns,
			},
		}
		if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func hasOtherGatewayModeSRRForUpstream(ctx context.Context, c client.Client, self *srrv1alpha1.SharedRouteRegistry, upstreamNS string) (bool, error) {
	var list srrv1alpha1.SharedRouteRegistryList
	if err := c.List(ctx, &list); err != nil {
		return false, err
	}
	for i := range list.Items {
		other := &list.Items[i]
		if other.UID == self.UID {
			continue
		}
		switch other.Spec.RouteMode {
		case "", srrv1alpha1.RouteModeGateway:
		default:
			continue
		}
		otherNS := other.Spec.Upstream.ServiceNamespace
		if otherNS == "" {
			otherNS = other.Namespace
		}
		if otherNS == upstreamNS {
			return true, nil
		}
	}
	return false, nil
}

// UpdateSRRStatus writes ReconcileResult onto srr.status. Idempotent when
// status is unchanged.
func UpdateSRRStatus(ctx context.Context, c client.Client, srr *srrv1alpha1.SharedRouteRegistry, res ReconcileResult) error {
	if srr == nil {
		return fmt.Errorf("srr is nil")
	}
	if res.Status == "" {
		return nil
	}
	cond := metav1.Condition{
		Type:               ConditionReady,
		Status:             res.Status,
		Reason:             res.Reason,
		Message:            res.Message,
		ObservedGeneration: srr.Generation,
		LastTransitionTime: metav1.Now(),
	}
	patched := srr.DeepCopy()
	patched.Status.ObservedGeneration = srr.Generation
	patched.Status.HTTPRouteName = res.HTTPRouteName
	patched.Status.Conditions = upsertCondition(patched.Status.Conditions, cond)
	if statusEqual(srr.Status, patched.Status) {
		return nil
	}
	return c.Status().Patch(ctx, patched, client.MergeFrom(srr))
}

func upsertCondition(in []metav1.Condition, c metav1.Condition) []metav1.Condition {
	for i := range in {
		if in[i].Type == c.Type {
			if in[i].Status == c.Status && in[i].Reason == c.Reason && in[i].Message == c.Message {
				in[i].ObservedGeneration = c.ObservedGeneration
				return in
			}
			in[i] = c
			return in
		}
	}
	return append(in, c)
}

func statusEqual(a, b srrv1alpha1.SharedRouteRegistryStatus) bool {
	if a.HTTPRouteName != b.HTTPRouteName || a.ObservedGeneration != b.ObservedGeneration {
		return false
	}
	if len(a.Conditions) != len(b.Conditions) {
		return false
	}
	for i := range a.Conditions {
		ac, bc := a.Conditions[i], b.Conditions[i]
		if ac.Type != bc.Type || ac.Status != bc.Status || ac.Reason != bc.Reason || ac.Message != bc.Message {
			return false
		}
	}
	return true
}

func stampedBFLUser(srr *srrv1alpha1.SharedRouteRegistry) string {
	if srr == nil || srr.Annotations == nil {
		return ""
	}
	// Authenticated routes use the session identity. Owner stamps are
	// limited to routes configured without authentication.
	if isApplicationSRR(srr) && srrAuthMode(srr) != gateway.AuthModeNone {
		return ""
	}
	return strings.TrimSpace(srr.Annotations[gateway.AnnotationStampBFLUser])
}

func httpRouteName(srr *srrv1alpha1.SharedRouteRegistry) string {
	return srr.Name
}

func setOwnerSRR(obj client.Object, srr *srrv1alpha1.SharedRouteRegistry) {
	if obj.GetNamespace() != srr.GetNamespace() {
		return
	}
	t := true
	ref := metav1.OwnerReference{
		APIVersion:         srrv1alpha1.GroupVersion.String(),
		Kind:               "SharedRouteRegistry",
		Name:               srr.Name,
		UID:                srr.UID,
		Controller:         &t,
		BlockOwnerDeletion: &t,
	}
	refs := obj.GetOwnerReferences()
	for i, r := range refs {
		if r.UID == srr.UID {
			refs[i] = ref
			obj.SetOwnerReferences(refs)
			return
		}
	}
	obj.SetOwnerReferences(append(refs, ref))
}
