package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	iam "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	srrv1alpha1 "github.com/beclab/Olares/framework/app-service/pkg/gateway/v1alpha1"
)

// AnnotationRouteMode is the per-Application opt-in: app-service emits a SRR
// only when the value equals AnnotationRouteModeGateway.
const (
	AnnotationRouteMode        = "gateway.olares.io/route-mode"
	AnnotationRouteModeGateway = "gateway"
)

// ResourceName derives the legacy SRR name from the Application short name.
// Kept to delete legacy SRRs named "shared-<appName>".
func ResourceName(appName string) string {
	return fmt.Sprintf("shared-%s", appName)
}

// ResourceNameForEntrance names one SRR per sharedEntrance, identified by
// appid + entranceName so the name survives Application rename / Helm upgrades.
// Returns "" if either input is empty so the caller can fail closed.
func ResourceNameForEntrance(appid, entranceName string) string {
	appid = strings.ToLower(strings.TrimSpace(appid))
	entranceName = strings.ToLower(strings.TrimSpace(entranceName))
	if appid == "" || entranceName == "" {
		return ""
	}
	return fmt.Sprintf("shared-%s-%s", appid, entranceName)
}

// ResourceNameForEntranceApp names one SRR per application entrance.
// Returns "" if either input is empty so the caller can fail closed.
func ResourceNameForEntranceApp(appid, entranceName string) string {
	appid = strings.ToLower(strings.TrimSpace(appid))
	entranceName = strings.ToLower(strings.TrimSpace(entranceName))
	if appid == "" || entranceName == "" {
		return ""
	}
	return fmt.Sprintf("app-%s-%s", appid, entranceName)
}

// IsOptedIn reports whether the Application carries the gateway opt-in
// annotation. Callers must also check appcfg.IsGatewaySharedApp(app).
func IsOptedIn(app *appv1alpha1.Application) bool {
	if app == nil || app.Annotations == nil {
		return false
	}
	return app.Annotations[AnnotationRouteMode] == AnnotationRouteModeGateway
}

// BuildSpecForEntrance projects one entrance into a SharedRouteRegistrySpec.
// Shared class hostPatterns use <hash>.shared.olares.com (SharedMeshDomain);
// application class patterns keep <prefix>.*.<platformDomain>.
func BuildSpecForEntrance(app *appv1alpha1.Application, entrance appv1alpha1.Entrance,
	entranceIndex, entranceCount int, svc *corev1.Service, platformDomain string,
	entranceClass srrv1alpha1.EntranceClass) (srrv1alpha1.SharedRouteRegistrySpec, error) {
	if app == nil {
		return srrv1alpha1.SharedRouteRegistrySpec{}, errors.New("application is nil")
	}
	if entrance.Name == "" {
		return srrv1alpha1.SharedRouteRegistrySpec{}, errors.New("entrance has empty name")
	}
	if svc == nil {
		return srrv1alpha1.SharedRouteRegistrySpec{}, errors.New("upstream service is nil")
	}
	if entranceIndex < 0 || entranceIndex >= entranceCount {
		return srrv1alpha1.SharedRouteRegistrySpec{}, fmt.Errorf("entrance index out of range: index=%d count=%d",
			entranceIndex, entranceCount)
	}
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	if appid == "" {
		return srrv1alpha1.SharedRouteRegistrySpec{}, errors.New("application spec.appid is empty")
	}
	platformDomain = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(platformDomain, ".")))
	if platformDomain == "" {
		return srrv1alpha1.SharedRouteRegistrySpec{}, errors.New("platformDomain is empty")
	}

	class := entranceClass
	if class == "" {
		class = srrv1alpha1.EntranceClassShared
	}

	var patterns []string
	switch class {
	case srrv1alpha1.EntranceClassApplication:
		// Primary = Resolve(defaultThirdLevel|EntranceID); when default
		// overrides, also keep the hash EntranceID so both friendly and
		// canonical hosts hit app-gateway (CoreDNS + HTTPRoute).
		patterns = applicationEntranceHostPatterns(app, entranceIndex, platformDomain)
	default:
		var err error
		isShared := appv1alpha1.IsShared(app)
		pattern, err := appcfg.LogicalHostPattern(appid, entranceIndex, entranceCount, platformDomain, isShared)
		if err != nil {
			return srrv1alpha1.SharedRouteRegistrySpec{}, err
		}
		patterns = []string{pattern}
	}
	norms := make([]string, 0, len(patterns))
	seen := make(map[string]struct{}, len(patterns))
	for _, pattern := range patterns {
		norm, err := NormalizeHostOrLogicalPattern(pattern)
		if err != nil {
			return srrv1alpha1.SharedRouteRegistrySpec{}, fmt.Errorf("normalize host pattern %q: %w", pattern, err)
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		norms = append(norms, norm)
	}
	if len(norms) == 0 {
		return srrv1alpha1.SharedRouteRegistrySpec{}, errors.New("no usable host patterns")
	}

	upstream := srrv1alpha1.UpstreamRef{
		ServiceName:      svc.Name,
		ServiceNamespace: svc.Namespace,
	}
	if port := HTTPPort(svc, entrance.Port); port > 0 {
		upstream.Port = port
	} else {
		return srrv1alpha1.SharedRouteRegistrySpec{}, fmt.Errorf("service %s/%s has no usable TCP port", svc.Namespace, svc.Name)
	}

	return srrv1alpha1.SharedRouteRegistrySpec{
		RouteMode:     srrv1alpha1.RouteModeGateway,
		EntranceClass: class,
		HostPatterns:  norms,
		Upstream:      upstream,
	}, nil
}

// applicationEntranceHostPatterns returns SRR hostPatterns for an application
// entrance. Order: resolved primary (defaultThirdLevel or EntranceID), then
// the bare EntranceID when an override is active so hash hosts stay on
// app-gateway alongside the friendly name.
func applicationEntranceHostPatterns(app *appv1alpha1.Application, entranceIndex int, platformDomain string) []string {
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	entrances := app.Spec.Entrances
	canonical := appv1alpha1.EntranceID(appid, entranceIndex, len(entrances))
	primary := applicationEntranceHostPrefix(app, entranceIndex)

	out := []string{fmt.Sprintf("%s.*.%s", primary, platformDomain)}
	if primary != canonical && canonical != "" {
		out = append(out, fmt.Sprintf("%s.*.%s", canonical, platformDomain))
	}
	return out
}

// applicationEntranceHostPrefix returns the Host label used for an application
// entrance SRR primary pattern. It mirrors l4 buildAppVirtualHosts: parse
// defaultThirdLevelDomainConfig and call the shared api helper; on missing or
// malformed settings it falls back to EntranceID.
func applicationEntranceHostPrefix(app *appv1alpha1.Application, entranceIndex int) string {
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	entrances := app.Spec.Entrances
	if entranceIndex < 0 || entranceIndex >= len(entrances) {
		return appv1alpha1.EntranceID(appid, entranceIndex, len(entrances))
	}

	settings := app.Spec.Settings
	if entryApplication(app) && appcfg.IsShared(app) {
		settings = app.EffectiveSettings(app.Spec.Owner)
	}
	return entranceHostPrefixFromSettings(app, entranceIndex, settings)
}

func applicationEntranceHostPrefixForViewer(app *appv1alpha1.Application, entranceIndex int, viewer string) string {
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	entrances := app.Spec.Entrances
	if entranceIndex < 0 || entranceIndex >= len(entrances) {
		return appv1alpha1.EntranceID(appid, entranceIndex, len(entrances))
	}
	return entranceHostPrefixFromSettings(app, entranceIndex, app.EffectiveSettings(viewer))
}

func entranceHostPrefixFromSettings(app *appv1alpha1.Application, entranceIndex int, settings map[string]string) string {
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	entrances := app.Spec.Entrances
	var cfgs []appv1alpha1.DefaultThirdLevelDomainConfig
	if raw := settings["defaultThirdLevelDomainConfig"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfgs); err != nil {
			klog.Warningf("applicationEntranceHostPrefix: defaultThirdLevelDomainConfig unmarshal error app=%s: %v",
				app.Spec.Name, err)
		}
	}

	ptrs := make([]*appv1alpha1.Entrance, len(entrances))
	for i := range entrances {
		ptrs[i] = &entrances[i]
	}
	return appv1alpha1.ResolveEntranceIDWithDefaultThirdLevelDomainOverride(ptrs, entranceIndex, appid, cfgs)
}

// HTTPPort prefers the entrance-declared port; otherwise the first TCP port
// on the service. Returns 0 when nothing matches.
func HTTPPort(svc *corev1.Service, preferred int32) int32 {
	if svc == nil {
		return 0
	}
	for _, p := range svc.Spec.Ports {
		if p.Protocol != "" && p.Protocol != corev1.ProtocolTCP {
			continue
		}
		if preferred > 0 && p.Port == preferred {
			return p.Port
		}
	}
	for _, p := range svc.Spec.Ports {
		if p.Protocol == "" || p.Protocol == corev1.ProtocolTCP {
			return p.Port
		}
	}
	if preferred > 0 {
		return preferred
	}
	return 0
}

// ReconcileForEntrance creates or updates the per-entrance SRR in the
// Application's workload namespace, owned by the Application for GC.
func ReconcileForEntrance(ctx context.Context, c client.Client, app *appv1alpha1.Application,
	entrance appv1alpha1.Entrance, spec srrv1alpha1.SharedRouteRegistrySpec) (*srrv1alpha1.SharedRouteRegistry, error) {
	if app == nil {
		return nil, errors.New("application is nil")
	}
	ns := app.Spec.Namespace
	if ns == "" {
		return nil, errors.New("application has empty spec.namespace")
	}
	appid := strings.ToLower(strings.TrimSpace(app.Spec.Appid))
	name := resourceNameForClass(appid, entrance.Name, spec.EntranceClass)
	if name == "" {
		return nil, fmt.Errorf("compute SRR name for entrance %q on app %s", entrance.Name, app.Spec.Name)
	}

	owned := entryApplication(app) && spec.EntranceClass == srrv1alpha1.EntranceClassApplication
	got := &srrv1alpha1.SharedRouteRegistry{}
	getErr := c.Get(ctx, types.NamespacedName{Namespace: ns, Name: name}, got)
	switch {
	case apierrors.IsNotFound(getErr):
		obj := &srrv1alpha1.SharedRouteRegistry{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: ns,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "app-service",
					"app.kubernetes.io/instance":   app.Spec.Name,
					"gateway.olares.io/appid":      appid,
					"gateway.olares.io/entrance":   entrance.Name,
				},
				OwnerReferences: ownerRefs(app),
			},
			Spec: spec,
		}
		if owned {
			obj.Annotations = map[string]string{"gateway.olares.io/extauth-user": app.Spec.Owner}
		}
		if err := c.Create(ctx, obj); err != nil {
			return nil, fmt.Errorf("create SRR %s/%s: %w", ns, name, err)
		}
		return obj, nil
	case getErr != nil:
		return nil, fmt.Errorf("get SRR %s/%s: %w", ns, name, getErr)
	}

	patched := got.DeepCopy()
	if owned || entryApplication(app) && spec.EntranceClass == srrv1alpha1.EntranceClassShared {
		if !metav1.IsControlledBy(got, app) || len(got.OwnerReferences) != 1 || got.Labels["app.kubernetes.io/managed-by"] != "app-service" {
			return nil, fmt.Errorf("foreign application entrance")
		}
	}
	if owned {
		if patched.Annotations == nil {
			patched.Annotations = map[string]string{}
		}
		patched.Annotations["gateway.olares.io/extauth-user"] = app.Spec.Owner
	}
	patched.Spec = spec
	if !ownerRefAlreadyPresent(patched.OwnerReferences, app.UID) {
		patched.OwnerReferences = append(patched.OwnerReferences, ownerRefs(app)...)
	}
	if patched.Labels == nil {
		patched.Labels = map[string]string{}
	}
	patched.Labels["app.kubernetes.io/managed-by"] = "app-service"
	patched.Labels["app.kubernetes.io/instance"] = app.Spec.Name
	patched.Labels["gateway.olares.io/appid"] = appid
	patched.Labels["gateway.olares.io/entrance"] = entrance.Name

	if reflect.DeepEqual(patched, got) {
		return got, nil
	}
	if err := c.Patch(ctx, patched, client.MergeFromWithOptions(got, client.MergeFromWithOptimisticLock{})); err != nil {
		return nil, fmt.Errorf("patch SRR %s/%s: %w", ns, name, err)
	}
	return patched, nil
}

// Delete removes the legacy "shared-<appName>" SRR. Missing objects are ignored.
func Delete(ctx context.Context, c client.Client, app *appv1alpha1.Application) error {
	if app == nil || app.Spec.Namespace == "" {
		return nil
	}
	obj := &srrv1alpha1.SharedRouteRegistry{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: app.Spec.Namespace,
			Name:      ResourceName(app.Spec.Name),
		},
	}
	if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete SRR %s/%s: %w", obj.Namespace, obj.Name, err)
	}
	return nil
}

// PruneEntranceSRRs removes any SRR labeled app.kubernetes.io/instance=<app>
// whose name is not in keep (e.g. after sharedEntrances was trimmed).
func PruneEntranceSRRs(ctx context.Context, c client.Client, app *appv1alpha1.Application, keep map[string]struct{}) error {
	if app == nil || app.Spec.Namespace == "" {
		return nil
	}
	list := &srrv1alpha1.SharedRouteRegistryList{}
	if err := c.List(ctx, list,
		client.InNamespace(app.Spec.Namespace),
		client.MatchingLabels{"app.kubernetes.io/instance": app.Spec.Name},
	); err != nil {
		return fmt.Errorf("list SRRs for prune: %w", err)
	}
	legacyName := ResourceName(app.Spec.Name)
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.Name == legacyName {
			continue
		}
		if _, ok := keep[obj.Name]; ok {
			continue
		}
		if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("prune SRR %s/%s: %w", obj.Namespace, obj.Name, err)
		}
	}
	return nil
}

// DeleteAllForApp removes every SRR owned by the Application (legacy and
// per-entrance forms). Used when the app is uninstalled or opts out.
func DeleteAllForApp(ctx context.Context, c client.Client, app *appv1alpha1.Application) error {
	if app == nil || app.Spec.Namespace == "" {
		return nil
	}
	if err := Delete(ctx, c, app); err != nil {
		return err
	}
	list := &srrv1alpha1.SharedRouteRegistryList{}
	if err := c.List(ctx, list, client.InNamespace(app.Spec.Namespace), client.MatchingLabels{
		"app.kubernetes.io/instance": app.Spec.Name,
	}); err != nil {
		return fmt.Errorf("list SRRs for app %s: %w", app.Spec.Name, err)
	}
	for i := range list.Items {
		obj := &list.Items[i]
		if err := c.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete SRR %s/%s: %w", obj.Namespace, obj.Name, err)
		}
	}
	return nil
}

func ownerRefs(app *appv1alpha1.Application) []metav1.OwnerReference {
	if app == nil || app.UID == "" {
		return nil
	}
	gvk := app.GroupVersionKind()
	if gvk.Kind == "" {
		gvk.Group = "app.bytetrade.io"
		gvk.Version = "v1alpha1"
		gvk.Kind = "Application"
	}
	t := true
	return []metav1.OwnerReference{{
		APIVersion:         gvk.GroupVersion().String(),
		Kind:               gvk.Kind,
		Name:               app.Name,
		UID:                app.UID,
		BlockOwnerDeletion: &t,
		Controller:         &t,
	}}
}

func ownerRefAlreadyPresent(refs []metav1.OwnerReference, uid types.UID) bool {
	for _, r := range refs {
		if r.UID == uid {
			return true
		}
	}
	return false
}

func resourceNameForClass(appid, entranceName string, entranceClass srrv1alpha1.EntranceClass) string {
	if entranceClass == srrv1alpha1.EntranceClassApplication {
		return ResourceNameForEntranceApp(appid, entranceName)
	}
	return ResourceNameForEntrance(appid, entranceName)
}

// ApplicationAuthorities is shared by the producer and the independent
// admission check. A wildcard is never a published tenant authority.
func ApplicationAuthorities(app *appv1alpha1.Application, index int, zone string) ([]string, error) {
	if index < 0 || index >= len(app.Spec.Entrances) || len(validation.IsDNS1123Subdomain(zone)) != 0 {
		return nil, errors.New("invalid application zone")
	}
	local, _, _ := strings.Cut(zone, ".")
	var hosts []string
	seen := map[string]bool{}
	add := func(host string) error {
		if len(validation.IsDNS1123Subdomain(host)) != 0 {
			return errors.New("invalid application authority")
		}
		if !seen[host] {
			hosts = append(hosts, host)
			seen[host] = true
		}
		return nil
	}
	prefix := func(label string) error {
		if len(validation.IsDNS1123Label(label)) != 0 {
			return errors.New("invalid entrance prefix")
		}
		if err := add(label + "." + zone); err != nil {
			return err
		}
		return add(label + "." + local + ".olares.local")
	}
	for _, logical := range applicationEntranceHostPatterns(app, index, zone) {
		label, _, _ := strings.Cut(logical, ".*.")
		if err := prefix(label); err != nil {
			return nil, err
		}
	}
	if raw := app.EffectiveSettings(app.Spec.Owner)["customDomain"]; raw != "" {
		var custom map[string]map[string]string
		if json.Unmarshal([]byte(raw), &custom) != nil {
			return nil, errors.New("invalid custom domain")
		}
		item := custom[app.Spec.Entrances[index].Name]
		if name := item["third_level_domain"]; name != "" {
			if err := prefix(name); err != nil {
				return nil, err
			}
		}
		if host := item["third_party_domain"]; host != "" {
			pair, err := tls.X509KeyPair([]byte(item["cert"]), []byte(item["key"]))
			if err != nil || pair.Leaf == nil {
				return nil, errors.New("invalid domain credential")
			}
			chain := x509.NewCertPool()
			for _, der := range pair.Certificate[1:] {
				cert, err := x509.ParseCertificate(der)
				if err != nil {
					return nil, errors.New("invalid domain chain")
				}
				chain.AddCert(cert)
			}
			if _, err = pair.Leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: chain}); err != nil {
				return nil, errors.New("unverified domain")
			}
			if err := add(host); err != nil {
				return nil, err
			}
		}
	}
	return hosts, nil
}

// ViewerTenant is one local account that may open a Shared user entrance.
type ViewerTenant struct {
	UID, CreatorUID types.UID
	Name            string
	Zone            string
	Ephemeral       bool
	Active          bool
}

// ViewerRoute is the exact host set bound to one viewer tenant.
type ViewerRoute struct {
	Viewer ViewerTenant
	Hosts  []string
}

// ListViewerTenants returns the current local accounts that can own a viewer
// entrance. Incomplete lists fail closed.
func ListViewerTenants(ctx context.Context, c client.Reader) ([]ViewerTenant, error) {
	if c == nil {
		return nil, errors.New("missing viewer inventory reader")
	}
	var users iam.UserList
	if err := c.List(ctx, &users); err != nil {
		return nil, err
	}
	if users.Continue != "" || users.RemainingItemCount != nil && *users.RemainingItemCount != 0 {
		return nil, errors.New("incomplete viewer inventory")
	}
	byName := make(map[string]iam.User, len(users.Items))
	for i := range users.Items {
		byName[users.Items[i].Name] = users.Items[i]
	}
	out := make([]ViewerTenant, 0, len(users.Items))
	for i := range users.Items {
		u := users.Items[i]
		if u.UID == "" || u.DeletionTimestamp != nil || len(validation.IsDNS1123Label(u.Name)) != 0 {
			continue
		}
		guest := false
		if flag := u.Annotations["bytetrade.io/is-ephemeral"]; flag != "" {
			parsed, err := strconv.ParseBool(flag)
			if err != nil {
				klog.Warningf("gateway: skip viewer invalid ephemeral flag")
				continue
			}
			guest = parsed
		}
		zoneOwner := u
		if guest {
			creator, ok := byName[u.Annotations["bytetrade.io/creator"]]
			if !ok || creator.UID == "" || creator.DeletionTimestamp != nil || creator.UID == u.UID {
				klog.Warningf("gateway: skip viewer missing zone")
				continue
			}
			if flag := creator.Annotations["bytetrade.io/is-ephemeral"]; flag != "" {
				if parsed, err := strconv.ParseBool(flag); err != nil || parsed {
					klog.Warningf("gateway: skip viewer missing zone")
					continue
				}
			}
			zoneOwner = creator
		}
		zone := zoneOwner.Annotations["bytetrade.io/zone"]
		if zone == "" || len(validation.IsDNS1123Subdomain(zone)) != 0 {
			klog.Warningf("gateway: skip viewer missing zone")
			continue
		}
		v := ViewerTenant{UID: u.UID, Name: u.Name, Zone: zone, Ephemeral: guest, Active: activeusers.IsActivated(&u)}
		if guest {
			v.CreatorUID = zoneOwner.UID
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b ViewerTenant) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// SharedViewerAuthorities returns the union of per-viewer exact hosts and the
// same hosts grouped by viewer. Verified third-party domains belong to the owner only.
func SharedViewerAuthorities(app *appv1alpha1.Application, index int, viewers []ViewerTenant) ([]string, []ViewerRoute, error) {
	if app == nil || index < 0 || index >= len(app.Spec.Entrances) {
		return nil, nil, errors.New("invalid application entrance")
	}
	if len(viewers) == 0 {
		return nil, nil, errors.New("missing viewer inventory")
	}
	seen := map[string]bool{}
	var union []string
	routes := make([]ViewerRoute, 0, len(viewers))
	for _, viewer := range viewers {
		hosts, err := viewerEntranceHosts(app, index, viewer)
		if err != nil {
			return nil, nil, err
		}
		routes = append(routes, ViewerRoute{Viewer: viewer, Hosts: hosts})
		for _, host := range hosts {
			if seen[host] {
				return nil, nil, errors.New("ambiguous viewer authority")
			}
			seen[host] = true
			union = append(union, host)
		}
	}
	slices.Sort(union)
	return union, routes, nil
}

func viewerEntranceHosts(app *appv1alpha1.Application, index int, viewer ViewerTenant) ([]string, error) {
	if len(validation.IsDNS1123Label(viewer.Name)) != 0 || len(validation.IsDNS1123Subdomain(viewer.Zone)) != 0 {
		return nil, errors.New("invalid viewer tenant")
	}
	local, _, _ := strings.Cut(viewer.Zone, ".")
	var hosts []string
	seen := map[string]bool{}
	add := func(host string) error {
		if len(validation.IsDNS1123Subdomain(host)) != 0 {
			return errors.New("invalid application authority")
		}
		if !seen[host] {
			hosts = append(hosts, host)
			seen[host] = true
		}
		return nil
	}
	prefix := func(label string) error {
		if viewer.Ephemeral {
			label += "-" + viewer.Name
		}
		if len(validation.IsDNS1123Label(label)) != 0 {
			return errors.New("invalid entrance prefix")
		}
		if err := add(label + "." + viewer.Zone); err != nil {
			return err
		}
		return add(label + "." + local + ".olares.local")
	}
	primary := applicationEntranceHostPrefixForViewer(app, index, viewer.Name)
	canonical := appv1alpha1.EntranceID(strings.ToLower(strings.TrimSpace(app.Spec.Appid)), index, len(app.Spec.Entrances))
	if err := prefix(primary); err != nil {
		return nil, err
	}
	if primary != canonical && canonical != "" {
		if err := prefix(canonical); err != nil {
			return nil, err
		}
	}
	if raw := app.EffectiveSettings(viewer.Name)["customDomain"]; raw != "" {
		var custom map[string]map[string]string
		if json.Unmarshal([]byte(raw), &custom) != nil {
			return nil, errors.New("invalid custom domain")
		}
		item := custom[app.Spec.Entrances[index].Name]
		if name := item["third_level_domain"]; name != "" {
			if err := prefix(name); err != nil {
				return nil, err
			}
		}
		// Keep the installation owner's verified third-party domain on the
		// owner route only. Other viewers do not inherit that host.
		if viewer.Name == app.Spec.Owner && !viewer.Ephemeral {
			if host := item["third_party_domain"]; host != "" {
				if err := addVerifiedThirdPartyHost(item, host, add); err != nil {
					return nil, err
				}
			}
		}
	}
	slices.Sort(hosts)
	return hosts, nil
}

func addVerifiedThirdPartyHost(item map[string]string, host string, add func(string) error) error {
	pair, err := tls.X509KeyPair([]byte(item["cert"]), []byte(item["key"]))
	if err != nil || pair.Leaf == nil {
		return errors.New("invalid domain credential")
	}
	chain := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return errors.New("invalid domain chain")
		}
		chain.AddCert(cert)
	}
	if _, err = pair.Leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: chain}); err != nil {
		return errors.New("unverified domain")
	}
	return add(host)
}

func hostSetsEqual(a, b []string) bool {
	left, right := slices.Clone(a), slices.Clone(b)
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(left, right)
}

// HostSetsEqual reports whether two authority lists contain the same hosts.
func HostSetsEqual(a, b []string) bool {
	return hostSetsEqual(a, b)
}
