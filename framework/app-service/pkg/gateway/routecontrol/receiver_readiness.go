package routecontrol

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	catalog "github.com/beclab/Olares/framework/app-service/networkpolicy"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
	app "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	equality "k8s.io/apimachinery/pkg/api/equality"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Gateway identity is shared by all entrances. Authorize the cross-namespace
// backend reference before issuing its ReferenceGrant or changing injection.
func checkSharedBackendBinding(ctx context.Context, c client.Client, r *srrv1alpha1.SharedRouteRegistry, svc *core.Service, port int32) error {
	owner := meta.GetControllerOf(r)
	if (r.Spec.EntranceClass != "" && r.Spec.EntranceClass != srrv1alpha1.EntranceClassShared) || owner == nil || owner.APIVersion != app.SchemeGroupVersion.String() || owner.Kind != "Application" || owner.UID == "" {
		return fmt.Errorf("shared backend requires its installed application")
	}
	var a app.Application
	if err := c.Get(ctx, client.ObjectKey{Name: owner.Name}, &a); err != nil {
		return err
	}
	if a.UID != owner.UID || a.DeletionTimestamp != nil || !gateway.IsOptedIn(&a) || a.Spec.Namespace != r.Namespace {
		return fmt.Errorf("shared backend application is not current")
	}
	for _, entry := range a.Spec.SharedEntrances {
		if entry.Name != "" && entry.Host == svc.Name && gateway.EntranceServicePort(svc, entry.Port) == port {
			bound, err := gateway.ResolveSharedEntranceService(ctx, c, &a, entry.Host)
			if err != nil {
				return err
			}
			if bound.Namespace == svc.Namespace && bound.UID == svc.UID {
				return nil
			}
		}
	}
	return fmt.Errorf("backend is outside the installed application's shared entrances")
}

// Routes observe the receiver contract and their independent L7 grants.
// Neither publishing nor withdrawing a route changes L4 connectivity.
func routeReceiversReady(ctx context.Context, c client.Reader, gw GatewayRef, r *srrv1alpha1.SharedRouteRegistry, svc *core.Service, port int32) error {
	if gw.gatewayNamespace() != defaultGatewayNS || gw.gatewayName() != defaultGatewayName {
		return fmt.Errorf("unrecognized Entry gateway")
	}
	if svc.Namespace != r.Namespace {
		if err := verifyRouteDependency(ctx, c, backendReferenceGrant(r, svc.Namespace, svc.Name)); err != nil {
			return err
		}
	}
	if !isApplicationSRR(r) || srrAuthMode(r) != gateway.AuthModeNone {
		authNS, err := entryAuthNamespace(ctx, c, r)
		if err != nil {
			return err
		}
		want := desiredRouteSecurityPolicy(r, authNS)
		if want == nil {
			return fmt.Errorf("missing entry authorization")
		}
		if err := verifyRouteDependency(ctx, c, want); err != nil {
			return err
		}
	}
	receiver, err := gateway.EntryReceiver(ctx, c, svc, port)
	if err != nil {
		return err
	}
	if err := requireReceiver(ctx, c, receiver); err != nil {
		return err
	}
	login := gateway.IsSystemWizardRoute(r) || isSystemLoginRoute(r)
	if !login && (!isApplicationSRR(r) || srrAuthMode(r) == gateway.AuthModeNone) {
		return nil
	}
	ns := autheliaNSForSRR(r)
	direct, err := usesDirectTenantAuth(ctx, c, "user-space-"+entryTenant(r))
	if err != nil {
		return err
	}
	if direct {
		if !login {
			var deny, policy netv1.NetworkPolicy
			if err := c.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: catalog.NamespaceDenyIngress}, &deny); err != nil {
				return err
			}
			if !catalog.IsDeny(&deny) {
				return fmt.Errorf("framework ingress isolation is pending")
			}
			if err := c.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: catalog.Prefix + "auth-backend-http-mesh"}, &policy); err != nil {
				return err
			}
			if !catalog.GatewayVerifyTransportReady(&policy) {
				return fmt.Errorf("waiting for gateway transport to Auth")
			}
			return nil
		}
		tenant := strings.TrimPrefix(ns, "user-system-")
		var space core.Namespace
		if err := c.Get(ctx, client.ObjectKey{Name: r.Namespace}, &space); err != nil {
			return err
		}
		if space.Name != "user-space-"+tenant {
			return fmt.Errorf("direct Auth has no current tenant namespace")
		}
		var auth core.Service
		if err := c.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: AutheliaBackendServiceName}, &auth); err != nil {
			return err
		}
		return requireReceiver(ctx, c, catalog.DirectLoginReceiver(&auth, &space))
	}
	var proxy, auth core.Service
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: AutheliaBackendServiceName}, &proxy); err != nil {
		return err
	}
	if !catalog.IsTenantAuthProxy(&proxy) {
		return fmt.Errorf("unexpected tenant Auth proxy Service")
	}
	if err := requireReceiver(ctx, c, catalog.GatewayReceiver(&proxy, AutheliaBackendPort)); err != nil {
		return err
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: "os-framework", Name: AutheliaBackendServiceName}, &auth); err != nil {
		return err
	}
	return requireReceiver(ctx, c, catalog.AuthReceiver(&auth, ns))
}

func requireReceiver(ctx context.Context, c client.Reader, want *netv1.NetworkPolicy) error {
	if want == nil {
		return fmt.Errorf("invalid mesh receiver Service or port")
	}
	var deny, live netv1.NetworkPolicy
	if err := c.Get(ctx, client.ObjectKey{Namespace: want.Namespace, Name: catalog.NamespaceDenyIngress}, &deny); err != nil {
		return err
	}
	if !catalog.IsDeny(&deny) {
		return fmt.Errorf("namespace %s ingress isolation is pending", want.Namespace)
	}
	key := client.ObjectKeyFromObject(want)
	if err := c.Get(ctx, key, &live); err != nil {
		return err
	}
	if live.DeletionTimestamp != nil || !labels.SelectorFromSet(want.Labels).Matches(labels.Set(live.Labels)) || !equality.Semantic.DeepEqual(live.Spec, want.Spec) || live.Annotations["meta.helm.sh/release-name"] != "" || !equality.Semantic.DeepEqual(live.OwnerReferences, want.OwnerReferences) {
		return fmt.Errorf("mesh receiver %s is not current", key)
	}
	return nil
}

func verifyRouteDependency(ctx context.Context, c client.Reader, want *unstructured.Unstructured) error {
	var live unstructured.Unstructured
	live.SetGroupVersionKind(want.GroupVersionKind())
	if err := c.Get(ctx, client.ObjectKeyFromObject(want), &live); err != nil {
		return err
	}
	if !live.GetDeletionTimestamp().IsZero() || live.GetLabels()[ManagedByLabel] != ManagedByValue ||
		live.GetLabels()[InstanceLabel] != want.GetLabels()[InstanceLabel] || !reflect.DeepEqual(live.Object["spec"], want.Object["spec"]) {
		return fmt.Errorf("%s %s does not match the route", live.GetKind(), client.ObjectKeyFromObject(want))
	}
	return nil
}
