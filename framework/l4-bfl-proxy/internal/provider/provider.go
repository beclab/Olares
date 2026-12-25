package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	sysv1alpha1 "github.com/beclab/api/api/sys.bytetrade.io/v1alpha1"
	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	"github.com/beclab/l4-bfl-proxy/internal/message"
	"github.com/beclab/l4-bfl-proxy/internal/tlsutil"
	"sigs.k8s.io/controller-runtime/pkg/client"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
	ctrlcache "sigs.k8s.io/controller-runtime/pkg/cache"
)

const (
	mapKey           = "default-bfl-proxy"
	retryDelay       = time.Second
	debounceInterval = 100 * time.Millisecond

	userAnnotationDid         = "bytetrade.io/did"
	userAnnotationZone        = "bytetrade.io/zone"
	userAnnotationTerminus    = "bytetrade.io/terminus-name"
	userAnnotationWizard      = "bytetrade.io/wizard-status"
	userAnnotationOwnerRole   = "bytetrade.io/owner-role"
	userLauncherAccessLevel   = "bytetrade.io/launcher-access-level"
	userLauncherAllowCIDR     = "bytetrade.io/launcher-allow-cidr"
	userAnnotationCreator     = "bytetrade.io/creator"
	userAnnotationIsEphemeral = "bytetrade.io/is-ephemeral"
	userDenyAllPolicy         = "bytetrade.io/deny-all"
	userLocalDomainIPDns      = "bytetrade.io/local-domain-dns-record"
	userRoleOwner             = "owner"

	settingsCustomDomain                 = "customDomain"
	settingsCustomDomainThirdLevelDomain = "third_level_domain"
	settingsCustomDomainThirdPartyDomain = "third_party_domain"
	settingsCustomDomainCert             = "cert"
	settingsCustomDomainKey              = "key"
	applicationAuthLevelPublic           = "public"

	nameSSLConfigMapName = "zone-ssl-config"
	userEnvLanguage      = "olares-user-language"
	defaultUserLanguage  = "en-US"
)

type Config struct {
	EntryMTLS           bool
	UserNamespacePrefix string
	SSLServerPort       int
	SSLProxyServerPort  int
}

type Provider struct {
	cache      ctrlcache.Cache
	apiReader  client.Reader
	resources  *message.ProviderResources
	cfg        *Config
	synced     atomic.Bool
	debounceCh chan struct{}
}

func New(c ctrlcache.Cache, apiReader client.Reader, resources *message.ProviderResources, cfg *Config) *Provider {
	return &Provider{
		cache:      c,
		apiReader:  apiReader,
		resources:  resources,
		cfg:        cfg,
		debounceCh: make(chan struct{}, 1),
	}
}

func (p *Provider) Name() string { return "provider" }

// SetupWithManager pre-registers informers and event handlers before the
// Manager starts. This ensures the cache includes User and Application
// informers in its initial sync, so cacheReadyCheck is accurate.
// Must be called before mgr.Start().
func (p *Provider) SetupWithManager(ctx context.Context) error {
	cmInformer, err := p.cache.GetInformer(ctx, &corev1.ConfigMap{})
	if err != nil {
		return fmt.Errorf("get configmap informer: %w", err)
	}

	appInformer, err := p.cache.GetInformer(ctx, &appv1alpha1.Application{})
	if err != nil {
		return fmt.Errorf("get application informer: %w", err)
	}

	userInformer, err := p.cache.GetInformer(ctx, &iamv1alpha2.User{})
	if err != nil {
		return fmt.Errorf("get user informer: %w", err)
	}

	svcInformer, err := p.cache.GetInformer(ctx, &corev1.Service{})
	if err != nil {
		return fmt.Errorf("get service informer: %w", err)
	}

	userEnvInformer, err := p.cache.GetInformer(ctx, &sysv1alpha1.UserEnv{})
	if err != nil {
		return fmt.Errorf("get userEnv informer: %w", err)
	}

	baseHandler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(_ interface{}) { p.notifyChanged() },
		UpdateFunc: func(_, _ interface{}) { p.notifyChanged() },
		DeleteFunc: func(_ interface{}) { p.notifyChanged() },
	}

	if _, err = cmInformer.AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			cm, ok := obj.(*corev1.ConfigMap)
			if !ok {
				return false
			}
			return isSSLConfigMap(cm, p.cfg.UserNamespacePrefix)
		},
		Handler: baseHandler,
	}); err != nil {
		return fmt.Errorf("add configmap event handler: %w", err)
	}

	if _, err := appInformer.AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			_, ok := obj.(*appv1alpha1.Application)
			return ok
		},
		Handler: baseHandler,
	}); err != nil {
		return fmt.Errorf("add application event handler failed: %w", err)
	}

	if _, err = userInformer.AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			user, ok := obj.(*iamv1alpha2.User)
			if !ok {
				return false
			}
			if user.Status.State != "Created" {
				return false
			}
			return true
		},
		Handler: baseHandler,
	}); err != nil {
		return fmt.Errorf("add user event handler: %w", err)
	}

	if _, err = svcInformer.AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			_, ok := obj.(*corev1.Service)
			return ok
		},
		Handler: baseHandler,
	}); err != nil {
		return fmt.Errorf("add service event handler: %w", err)
	}

	if _, err = userEnvInformer.AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			userEnv, ok := obj.(*sysv1alpha1.UserEnv)
			if !ok {
				return false
			}
			return isUserEnvLanguage(userEnv)
		},
		Handler: baseHandler,
	}); err != nil {
		return fmt.Errorf("add userEnv event handler: %w", err)
	}

	klog.Info("provider: informers and event handlers registered...")
	return nil
}

// Start is called by the Manager after the cache has synced.
// Informers are already registered and synced via SetupWithManager.
func (p *Provider) Start(ctx context.Context) error {
	p.synced.Store(true)
	klog.Info("provider: cache synced, publishing initial snapshot")
	if err := p.publishResources(ctx); err != nil {
		klog.Warningf("provider: initial publish failed, will retry: %v", err)
		p.scheduleRetry(ctx)
	}

	// Entry mTLS Secret is fetched by name (no cluster-wide secret informer).
	if p.cfg != nil && p.cfg.EntryMTLS {
		go p.entryMTLSPollLoop(ctx)
	}

	p.debounceLoop(ctx)
	klog.Info("provider: stopped...")
	return nil
}

func (p *Provider) entryMTLSPollLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// An unchanged credential does not require rebuilding every tenant.
			old, ok := p.resources.Load(mapKey)
			current := p.loadEntryMTLS(ctx)
			if !ok || old == nil || !sameEntry(old.EntryMTLS, current) {
				p.notifyChanged()
			}
		}
	}
}

func (p *Provider) notifyChanged() {
	if !p.synced.Load() {
		return
	}
	select {
	case p.debounceCh <- struct{}{}:
	default:
	}
}

// NotifyChanged is the exported version of notifyChanged, used as a callback
func (p *Provider) NotifyChanged() {
	p.notifyChanged()
}

func (p *Provider) debounceLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.debounceCh:
			timer := time.NewTimer(debounceInterval)
		drain:
			for {
				select {
				case <-p.debounceCh:
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(debounceInterval)
				case <-timer.C:
					break drain
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			if err := p.publishResources(ctx); err != nil {
				klog.Warningf("provider: publish failed, retrying in %v: %v", retryDelay, err)
				p.scheduleRetry(ctx)
			}
		}
	}
}

func (p *Provider) scheduleRetry(ctx context.Context) {
	go func() {
		select {
		case <-time.After(retryDelay):
			p.notifyChanged()
		case <-ctx.Done():
		}
	}()
}

func (p *Provider) publishResources(ctx context.Context) error {
	snapshot, err := p.buildResources(ctx)
	if err != nil {
		return err
	}

	snapshot.Sort()

	if old, ok := p.resources.Load(mapKey); ok && old.Equal(snapshot) {
		klog.V(4).Info("provider: snapshot unchanged, skipping...")
		return nil
	}
	p.resources.Store(mapKey, snapshot)
	klog.Infof("provider: published snapshot success...")

	return nil
}

func (p *Provider) buildResources(ctx context.Context) (*message.Resources, error) {
	res := &message.Resources{}
	rawAppsMap, err := p.getAppsMap(ctx)
	if err != nil {
		return nil, err
	}
	userList, err := p.getUsers(ctx)
	if err != nil {
		return nil, err
	}
	userEnvList, err := p.getUserEnvList(ctx)
	if err != nil {
		return nil, err
	}
	rawAppsMap = fanOutSharedApps(rawAppsMap, userList)
	users, err := p.listUsers(ctx, userList, rawAppsMap, userEnvList)
	if err != nil {
		return nil, err
	}
	res.Users = users
	if p.cfg != nil && p.cfg.EntryMTLS {
		bindWizardHandoffs(userList, users)
		res.EntryMTLS = p.loadEntryMTLS(ctx)
		res.UnavailableEntryUsers = unavailableEntryUsers(userList, users)
	}
	res.RegistryAvailable, err = p.registryAvailable(ctx)
	if err != nil {
		return nil, err
	}
	if res.RegistryAvailable {
		res.RegistryPodCIDRs = registryPodCIDRs(ctx, p.apiReader)
	}

	return res, nil
}

// Rebuild from the same Created users and serving zones on every snapshot,
// including cold starts. A handoff can only return a static response.
func bindWizardHandoffs(users []iamv1alpha2.User, serving []*message.UserInfo) {
	byName := make(map[string]*message.UserInfo, len(serving))
	for _, info := range serving {
		if !info.IsEphemeral && info.SSL != nil && info.SSL.Zone == info.Zone {
			byName[info.Name] = info
		}
	}
	bound := make(map[string]*iamv1alpha2.User, len(users))
	for i := range users {
		u := &users[i]
		info := byName[u.Name]
		if info == nil || info.Zone != getAnnotation(u, userAnnotationZone) ||
			u.UID == "" || u.DeletionTimestamp != nil || u.CreationTimestamp.IsZero() ||
			getAnnotation(u, userAnnotationIsEphemeral) != "false" || len(validation.IsDNS1123Label(u.Name)) != 0 {
			continue
		}
		name, domain, ok := strings.Cut(getAnnotation(u, userAnnotationTerminus), "@")
		if ok && name == u.Name && info.Zone == name+"."+domain && len(validation.IsDNS1123Subdomain(info.Zone)) == 0 {
			bound[u.Name] = u
		}
	}
	for _, guest := range bound {
		status := getAnnotation(guest, userAnnotationWizard)
		if (status != "wait_reset_password" && status != "completed") || getAnnotation(guest, userAnnotationOwnerRole) == userRoleOwner {
			continue
		}
		creator := bound[getAnnotation(guest, userAnnotationCreator)]
		// A deleted creator's replacement cannot inherit a guest by name.
		if creator == nil || creator.Name == "cli" || creator.UID == guest.UID || !creator.CreationTimestamp.Before(&guest.CreationTimestamp) ||
			getAnnotation(creator, userAnnotationWizard) != "completed" {
			continue
		}
		if role := getAnnotation(creator, userAnnotationOwnerRole); role != userRoleOwner && role != "admin" {
			continue
		}
		parent := byName[creator.Name]
		parent.WizardHandoffs = append(parent.WizardHandoffs, guest.Name)
	}
}

// An active owner's missing TLS configuration must not look like first-user
// bootstrap. The input inventory includes users omitted by listUsers.
func unavailableEntryUsers(users []iamv1alpha2.User, serving []*message.UserInfo) []string {
	ready := make(map[string]bool, len(serving))
	for _, user := range serving {
		ready[user.Name] = !user.IsEphemeral && user.SSL != nil && strings.TrimSpace(user.SSL.Zone) != ""
	}
	var unavailable []string
	for _, user := range users {
		ephemeral, _ := strconv.ParseBool(getAnnotation(&user, userAnnotationIsEphemeral))
		if ready[user.Name] || ephemeral || !user.DeletionTimestamp.IsZero() {
			continue
		}
		status := getAnnotation(&user, userAnnotationWizard)
		// BFL may have staged a ConfigMap but must still be able to retry
		// the User update that publishes the Zone and starts serving.
		if getAnnotation(&user, userAnnotationZone) != "" || status == "wait_reset_password" || status == "completed" {
			unavailable = append(unavailable, user.Name)
		}
	}
	return unavailable
}

const (
	entryMTLSNamespace  = "os-gateway"
	entryMTLSSecretName = "olares-l4-agw-client"
)

func sameEntry(a, b *message.EntryMTLSMaterial) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (p *Provider) loadEntryMTLS(ctx context.Context) *message.EntryMTLSMaterial {
	reader := p.apiReader
	if reader == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var sec corev1.Secret
	if err := reader.Get(ctx, client.ObjectKey{Namespace: entryMTLSNamespace, Name: entryMTLSSecretName}, &sec); err != nil {
		if !apierrors.IsNotFound(err) {
			klog.Errorf("provider: get entry mTLS secret failed: %v", err)
		}
		return nil
	}
	if !validEntrySecret(&sec) {
		return nil
	}
	return &message.EntryMTLSMaterial{
		ClientCert: string(sec.Data["client.crt"]),
		ClientKey:  string(sec.Data["client.key"]),
		CA:         string(sec.Data["ca.crt"]),
	}
}

func validEntrySecret(sec *corev1.Secret) bool {
	if sec.DeletionTimestamp != nil || len(sec.Data) != 3 {
		return false
	}
	pair, err := tls.X509KeyPair(sec.Data["client.crt"], sec.Data["client.key"])
	if err != nil || len(pair.Certificate) != 1 {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.IsCA || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "l4-bfl-proxy.entry.client" || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		return false
	}
	block, tail := pem.Decode(sec.Data["ca.crt"])
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(tail)) != 0 {
		return false
	}
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !root.IsCA || root.CheckSignatureFrom(root) != nil {
		return false
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, DNSName: leaf.DNSNames[0]})
	return err == nil
}

func (p *Provider) registryAvailable(ctx context.Context) (bool, error) {
	var svc corev1.Service
	err := p.cache.Get(ctx, client.ObjectKey{Namespace: "os-platform", Name: "zot"}, &svc)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get registry service: %w", err)
	}
	return true, nil
}

// fanOutSharedApps mutates the per-owner apps map so v3 / shared apps
// (labelled app.bytetrade.io/scope=shared) appear in EVERY user's slice
// unconditionally. Shared apps are open to all users, so every user gets
// the real upstream cluster routes — there is no per-user gate.
//
// v1 / v2 apps are left untouched — they remain only under their installer
// (Spec.Owner). The original entries for shared apps under their install-user
// owner are preserved (the admin who installed it still sees it via the
// admin branch anyway, and other users are added on top).
func fanOutSharedApps(rawAppsMap map[string][]*appv1alpha1.Application,
	userList []iamv1alpha2.User,
) map[string][]*appv1alpha1.Application {
	if len(rawAppsMap) == 0 || len(userList) == 0 {
		return rawAppsMap
	}

	// Collect v3 apps and de-dupe by name (the same v3 app should
	// only appear once in the cluster — but be defensive).
	v3Apps := make(map[string]*appv1alpha1.Application)
	for _, apps := range rawAppsMap {
		for _, app := range apps {
			if isSharedApp(app) {
				if _, ok := v3Apps[app.Spec.Name]; !ok {
					v3Apps[app.Spec.Name] = app
				}
			}
		}
	}
	if len(v3Apps) == 0 {
		return rawAppsMap
	}

	// Iterate shared apps in a deterministic (sorted) order so the
	// resulting per-user slice is stable across reconciles. Without this
	// the map-range randomness would produce different append orders each
	// pass and force unnecessary Envoy snapshot diffs downstream.
	v3Names := make([]string, 0, len(v3Apps))
	for name := range v3Apps {
		v3Names = append(v3Names, name)
	}
	sort.Strings(v3Names)

	for _, u := range userList {
		existing := make(map[string]bool, len(rawAppsMap[u.Name]))
		for _, app := range rawAppsMap[u.Name] {
			existing[app.Spec.Name] = true
		}

		for _, name := range v3Names {
			if existing[name] {
				continue
			}
			rawAppsMap[u.Name] = append(rawAppsMap[u.Name], v3Apps[name])
			existing[name] = true
		}
	}
	return rawAppsMap
}

func (p *Provider) privateShared(app *appv1alpha1.Application) bool {
	return p != nil && p.cfg != nil && p.cfg.EntryMTLS && isSharedApp(app)
}

func isSharedApp(app *appv1alpha1.Application) bool {
	return appv1alpha1.IsShared(app)
}

// buildAppInfos translates Application CRs into the AppInfo shape the
// translator consumes. For v3 apps the per-user overlay
// (Spec.UserSettings[username]) is applied to both Settings and Entrances
// so each user's xDS sees their own customDomain / authLevel choices.
//
// Owner on the resulting AppInfo is the viewer (username), matching the
// per-user fan-out semantics already used by `fanOutSharedApps`. The
// install-owner is still recoverable from app.Spec.Owner if a downstream
// consumer needs it (none today).
func (p *Provider) buildAppInfos(username string, appList []*appv1alpha1.Application) []*message.AppInfo {
	var result []*message.AppInfo
	for _, app := range appList {
		if app.Spec.Name == "" || app.Spec.Appid == "" {
			continue
		}

		effectiveEntrances := app.EffectiveEntrances(username)
		entrances := make([]*message.EntranceInfo, 0, len(effectiveEntrances))
		for _, e := range effectiveEntrances {
			entrances = append(entrances, &message.EntranceInfo{
				Name:            e.Name,
				Host:            e.Host,
				Port:            e.Port,
				AuthLevel:       e.AuthLevel,
				WindowPushState: e.WindowPushState,
				Type:            e.Type,
			})
		}

		ports := make([]*message.PortInfo, 0, len(app.Spec.Ports))
		for _, sp := range app.Spec.Ports {
			ports = append(ports, &message.PortInfo{
				Name:       sp.Name,
				Host:       sp.Host,
				Port:       sp.Port,
				ExposePort: sp.ExposePort,
				Protocol:   sp.Protocol,
			})
		}

		settings := app.EffectiveSettings(username)

		// For v3 fan-out, expose the viewer as Owner so downstream
		// per-user grouping by AppInfo.Owner keeps working. Non-v3
		// keeps the original install-owner.
		owner := app.Spec.Owner
		if isSharedApp(app) {
			owner = username
		}

		info := &message.AppInfo{
			Name:      app.Spec.Name,
			Appid:     app.Spec.Appid,
			IsSysApp:  app.Spec.IsSysApp,
			Namespace: app.Spec.Namespace,
			Owner:     owner,
			Entrances: entrances,
			Ports:     ports,
			Settings:  settings,
			IsShared:  isSharedApp(app),
		}
		result = append(result, info)
	}
	return result
}

func (p *Provider) listUsers(ctx context.Context, userList []iamv1alpha2.User, rawAppsMap map[string][]*appv1alpha1.Application, userEnvList []sysv1alpha1.UserEnv) ([]*message.UserInfo, error) {
	var result []*message.UserInfo

	// All users follow the single Only VPN switch stored on the owner.
	denyAllStatus := "0"
	ownerFound := false
	for i := range userList {
		if getAnnotation(&userList[i], userAnnotationOwnerRole) == userRoleOwner {
			denyAllStatus = getAnnotation(&userList[i], userDenyAllPolicy)
			ownerFound = true
			break
		}
	}
	if !ownerFound && len(userList) > 0 {
		return nil, errors.New("owner user not found")
	}

	getUserByName := func(name string) *iamv1alpha2.User {
		for i := range userList {
			if userList[i].Name == name {
				return &userList[i]
			}
			if name == "cli" && userList[i].Annotations[userAnnotationOwnerRole] == userRoleOwner {
				return &userList[i]
			}
		}
		return nil
	}
	getUserEnvByName := func(name string) *sysv1alpha1.UserEnv {
		for i := range userEnvList {
			if userEnvList[i].Namespace != fmt.Sprintf("%s-%s", p.cfg.UserNamespacePrefix, name) {
				continue
			}
			if userEnvList[i].Name != userEnvLanguage {
				continue
			}
			return &userEnvList[i]
		}
		return nil
	}

	getPublicAccessDomain := func(zone string, publicAppIDs, publicCustomDomainApps []string, denied string) []string {
		r := []string{zone}
		if denied != "1" {
			return r
		}
		for _, appID := range publicAppIDs {
			r = append(r, appID+"."+zone)
		}
		r = append(r, publicCustomDomainApps...)
		return r
	}

	for _, user := range userList {
		publicAppIDs, publicCustomDomainApps, _, customDomainAppsWithUsers := p.listApplicationDetails(user.Name, rawAppsMap[user.Name])

		isEphemeralAnno := getAnnotation(&user, userAnnotationIsEphemeral)
		if !isValidUser(&user) && isEphemeralAnno == "" {
			continue
		}

		isEphemeral := false
		if ok, parseErr := strconv.ParseBool(isEphemeralAnno); parseErr == nil && ok {
			isEphemeral = true
		}

		var (
			did, zone, localDomainIP string
			accLevel, allowCIDR      string
			allowedDomains           []string
			serverNameDomains        []string
		)
		annoUser := &user

		if isEphemeral {
			creator := getAnnotation(&user, userAnnotationCreator)
			creatorUser := getUserByName(creator)
			if creatorUser == nil {
				klog.Warningf("provider: ephemeral user %q has no creator", user.Name)
				continue
			}
			annoUser = creatorUser
		}
		did = getAnnotation(annoUser, userAnnotationDid)
		zone = getAnnotation(annoUser, userAnnotationZone)
		localDomainIP = getAnnotation(annoUser, userLocalDomainIPDns)
		accLevel = getAnnotation(annoUser, userLauncherAccessLevel)
		allowCIDR = getAnnotation(annoUser, userLauncherAllowCIDR)
		serverNameDomains = []string{zone, annoUser.Name + ".olares.local"}
		allowedDomains = appendHeadscaleAllowedDomains(
			getPublicAccessDomain(zone, publicAppIDs, publicCustomDomainApps, denyAllStatus),
			zone, annoUser.Name, denyAllStatus,
		)

		customDomainCerts := customDomainCertsForUser(user.Name, rawAppsMap[user.Name])
		validCustomDomains := make(map[string]bool, len(customDomainCerts))
		for _, c := range customDomainCerts {
			validCustomDomains[c.Domain] = true
		}
		// Only advertise custom domains that have a loadable TLS key pair.
		// Otherwise buildUserFilterChains would attach them to the zone cert.
		if userCustomDomains, ok := customDomainAppsWithUsers[annoUser.Name]; ok {
			for _, d := range userCustomDomains {
				if validCustomDomains[d] {
					serverNameDomains = append(serverNameDomains, d)
				}
			}
		}

		var accessLevel uint64
		if accLevel != "" {
			var err error
			accessLevel, err = strconv.ParseUint(accLevel, 10, 64)
			if err != nil {
				klog.Errorf("provider: user %q parse access level: %v", user.Name, err)
				continue
			}
		}

		denyAll, err := strconv.Atoi(denyAllStatus)
		if err != nil && denyAllStatus != "" {
			klog.Warningf("provider: user %q has invalid deny-all annotation value %q", user.Name, denyAllStatus)
		}

		cidrs := parseAllowCIDRs(allowCIDR)

		language := getUserLanguage(getUserEnvByName(user.Name))
		sslConfig, err := p.getSSLConfig(ctx, user.Name)
		if err != nil {
			if apierrors.IsNotFound(err) {
				klog.V(4).Infof("provider: user %s has no SSL configmap yet, skipping", user.Name)
				continue
			}
			return nil, err
		}
		if sslConfig.Zone == "" {
			klog.Warningf("provider: user %s SSL config has no zone, skipping HTTPS", user.Name)
			continue
		}
		if err := tlsutil.ValidateKeyPair(sslConfig.CertData, sslConfig.KeyData); err != nil {
			klog.Warningf("provider: user %s SSL cert/key invalid, skipping HTTPS: %v", user.Name, err)
			continue
		}
		masterNodeCIDR, err := p.getMasterNodeCIDR(ctx)
		if err != nil {
			return nil, err
		}

		info := &message.UserInfo{
			Name:              user.Name,
			Namespace:         fmt.Sprintf("%s-%s", p.cfg.UserNamespacePrefix, user.Name),
			Did:               did,
			Zone:              zone,
			IsEphemeral:       isEphemeral,
			AccessLevel:       accessLevel,
			AllowCIDRs:        cidrs,
			DenyAll:           denyAll == 1,
			AllowedDomains:    allowedDomains,
			ServerNameDomains: serverNameDomains,
			LocalDomainIP:     localDomainIP,
			CreateTimestamp:   user.CreationTimestamp.Unix(),
			Language:          language,
			Apps:              p.buildAppInfos(user.Name, rawAppsMap[user.Name]),
			SSL:               sslConfig,
			CustomDomainCerts: customDomainCerts,
			MasterNodeCIDR:    masterNodeCIDR,
		}
		result = append(result, info)
	}

	return result, nil
}

// customDomainCertsForUser derives the user's custom-domain TLS certs from the
// per-user `customDomain` settings on their apps, instead of from standalone
// cert ConfigMaps. Sourcing the cert (and therefore the filter-chain SNI) from
// the same JSON that drives the routing virtual host guarantees the two never
// desync: a domain the app no longer configures (empty third_party_domain) or
// one whose cert has not been issued yet (empty cert/key) produces no cert and
// thus no filter chain, so it can never 421 nor steal another user's SNI.
// Invalid PEM placeholders (e.g. cert/key = "test") are also skipped so they
// cannot NACK the whole Envoy SDS secret batch.
//
// Certs are de-duped by domain (first wins) and sorted by domain for stable
// output. CreatedAt is the app's creation time, feeding the xDS de-dup
// tie-break when two users legitimately claim the same domain.
func customDomainCertsForUser(username string, appList []*appv1alpha1.Application) []*message.CertInfo {
	var certs []*message.CertInfo
	seen := make(map[string]bool)
	for _, app := range appList {
		customDomainMap := getSettingsKeyMap(app, username, settingsCustomDomain)
		for _, entranceCustomDomain := range customDomainMap {
			domain := entranceCustomDomain[settingsCustomDomainThirdPartyDomain]
			certData := entranceCustomDomain[settingsCustomDomainCert]
			keyData := entranceCustomDomain[settingsCustomDomainKey]
			if domain == "" || certData == "" || keyData == "" {
				continue
			}
			if err := tlsutil.ValidateKeyPair(certData, keyData); err != nil {
				klog.Warningf("provider: user %s custom domain %q has invalid TLS cert/key, skipping: %v",
					username, domain, err)
				continue
			}
			if seen[domain] {
				continue
			}
			seen[domain] = true
			certs = append(certs, &message.CertInfo{
				Domain:    domain,
				CertData:  certData,
				KeyData:   keyData,
				CreatedAt: app.CreationTimestamp.Time,
			})
		}
	}
	sort.Slice(certs, func(i, j int) bool {
		return certs[i].Domain < certs[j].Domain
	})
	return certs
}

func (p *Provider) getSSLConfig(ctx context.Context, username string) (*message.SSLConfig, error) {
	var cm corev1.ConfigMap
	key := client.ObjectKey{
		Namespace: fmt.Sprintf("%s-%s", p.cfg.UserNamespacePrefix, username),
		Name:      nameSSLConfigMapName,
	}
	if err := p.cache.Get(ctx, key, &cm); err != nil {
		return nil, fmt.Errorf("get ssl configmap: %w", err)
	}

	cfg := &message.SSLConfig{
		Zone:     cm.Data["zone"],
		CertData: cm.Data["cert"],
		KeyData:  cm.Data["key"],
	}
	if ephStr, ok := cm.Data["ephemeral"]; ok {
		cfg.Ephemeral, _ = strconv.ParseBool(ephStr)
	}
	return cfg, nil
}

func getUserLanguage(userEnv *sysv1alpha1.UserEnv) string {
	if userEnv == nil {
		return defaultUserLanguage
	}
	return userEnv.GetEffectiveValue()
}

// listApplicationDetails summarises the viewer's per-user view of a set
// of Applications. For v3 apps the Settings/Entrances overlays are
// applied so the customDomain / authLevel slots read from
// UserSettings[username] instead of the global Settings. The viewer is
// also recorded as the per-domain "owner" so the rest of the pipeline
// associates this user's frontends with their own server_name list.
func (p *Provider) listApplicationDetails(username string, appList []*appv1alpha1.Application) ([]string, []string, []string, map[string][]string) {
	var publicApps []string
	var publicCustomDomainApps []string
	var customDomainApps []string
	customDomainAppsWithUsers := make(map[string][]string)

	for _, app := range appList {
		effectiveEntrances := app.EffectiveEntrances(username)
		if len(effectiveEntrances) == 0 {
			continue
		}

		var customDomains []string
		var customDomainsPrefix []string
		prefixes := appv1alpha1.Entrances(effectiveEntrances).EffectivePrefixes(app.Spec.Appid)
		var domainConfigs []appv1alpha1.DefaultThirdLevelDomainConfig
		if raw := app.EffectiveSettings(username)["defaultThirdLevelDomainConfig"]; raw != "" {
			if err := json.Unmarshal([]byte(raw), &domainConfigs); err != nil {
				klog.Warningf("listApplicationDetails: defaultThirdLevelDomainConfig unmarshal error: %v", err)
			}
		}
		// For v3 the install-owner is irrelevant — every user observing
		// the app gets their own customDomain bucket. For v1/v2 keep
		// the legacy behaviour: customDomain is keyed by install-owner.
		owner := app.Spec.Owner
		if isSharedApp(app) {
			owner = username
		}
		customDomainEntrancesMap := getSettingsKeyMap(app, username, settingsCustomDomain)

		for index, entrance := range effectiveEntrances {
			authLevel := entrance.AuthLevel

			if cdEntrance, ok := customDomainEntrancesMap[entrance.Name]; ok {
				if entrancePrefix := cdEntrance[settingsCustomDomainThirdLevelDomain]; entrancePrefix != "" {
					if authLevel == applicationAuthLevelPublic {
						customDomainsPrefix = append(customDomainsPrefix, entrancePrefix)
					}
				}
				if entranceCustomDomain := cdEntrance[settingsCustomDomainThirdPartyDomain]; entranceCustomDomain != "" {
					customDomainApps = append(customDomainApps, entranceCustomDomain)

					val := customDomainAppsWithUsers[owner]
					customDomainAppsWithUsers[owner] = append(val, entranceCustomDomain)

					if authLevel == applicationAuthLevelPublic {
						customDomains = append(customDomains, entranceCustomDomain)
					}
				}
			}

			if authLevel == applicationAuthLevelPublic {
				defaultPrefix := prefixes[index]
				prefix := appv1alpha1.ApplyDefaultThirdLevelDomainOverride(entrance.Name, defaultPrefix, domainConfigs)
				publicApps = append(publicApps, prefix)
				if entrance.Type == appv1alpha1.EntranceTypeDev && prefix != defaultPrefix {
					publicApps = append(publicApps, defaultPrefix)
				}
			}
		}

		publicApps = append(publicApps, customDomainsPrefix...)
		publicCustomDomainApps = append(publicCustomDomainApps, customDomains...)
	}

	return publicApps, publicCustomDomainApps, customDomainApps, customDomainAppsWithUsers
}

func (p *Provider) getAppsMap(ctx context.Context) (map[string][]*appv1alpha1.Application, error) {
	var appList appv1alpha1.ApplicationList
	if err := p.cache.List(ctx, &appList); err != nil {
		klog.Errorf("provider: list apps from cache: %v", err)
		return nil, fmt.Errorf("list apps from cache failed: %v", err)
	}
	appsMap := make(map[string][]*appv1alpha1.Application)
	for _, app := range appList.Items {
		appsMap[app.Spec.Owner] = append(appsMap[app.Spec.Owner], app.DeepCopy())
	}
	for owner := range appsMap {
		sort.Slice(appsMap[owner], func(i, j int) bool {
			return appsMap[owner][i].Name < appsMap[owner][j].Name
		})
	}
	return appsMap, nil
}

func (p *Provider) getUsers(ctx context.Context) ([]iamv1alpha2.User, error) {
	var userList iamv1alpha2.UserList
	if err := p.cache.List(ctx, &userList); err != nil {
		klog.Errorf("provider: list users from cache failed: %v", err)
		return nil, fmt.Errorf("list users from cache failed: %v", err)
	}
	users := make([]iamv1alpha2.User, 0)
	for _, user := range userList.Items {
		if user.Status.State != "Created" {
			continue
		}
		users = append(users, user)
	}
	return users, nil
}

func (p *Provider) getUserEnvList(ctx context.Context) ([]sysv1alpha1.UserEnv, error) {
	var userEnvList sysv1alpha1.UserEnvList
	if err := p.cache.List(ctx, &userEnvList, client.MatchingLabels{"sys.bytetrade.io/env-type": "language"}); err != nil {
		klog.Errorf("provider: list userEnv from cache failed: %v", err)
		return nil, fmt.Errorf("list userEnv from cache failed: %v", err)
	}
	return userEnvList.Items, nil
}

func (p *Provider) getMasterNodeCIDR(ctx context.Context) (string, error) {
	var nodeList corev1.NodeList
	if err := p.cache.List(ctx, &nodeList, client.HasLabels{"node-role.kubernetes.io/control-plane"}); err != nil {
		klog.Errorf("provider: list node failed: %v", err)
		return "", err
	}
	if len(nodeList.Items) == 0 {
		return "", errors.New("no master node found")
	}
	node := nodeList.Items[0]
	if len(node.Annotations) == 0 {
		klog.Warningf("provider: node %s with empty annotations", node.Name)
		return "", nil
	}
	cidr, ok := node.Annotations["projectcalico.org/IPv4Address"]
	if !ok {
		klog.Warningf("provider: node %s has no projectcalico.org/IPv4Address annotation", node.Name)
		return "", nil
	}
	return cidr, nil
}

func getAnnotation(user *iamv1alpha2.User, key string) string {
	if v, ok := user.Annotations[key]; ok && v != "" {
		return v
	}
	return ""
}

func isValidUser(user *iamv1alpha2.User) bool {
	return getAnnotation(user, userAnnotationDid) != "" && getAnnotation(user, userAnnotationZone) != ""
}

// getSettingsKeyMap unmarshals a Settings blob (e.g. "customDomain" or
// "policy") into a map keyed by entrance name. For v3 apps it reads the
// per-user overlay (Spec.UserSettings[username][key]) first; for v1/v2 it
// falls back to Spec.Settings[key].
func getSettingsKeyMap(app *appv1alpha1.Application, username, key string) map[string]map[string]string {
	r := make(map[string]map[string]string)
	settings := app.EffectiveSettings(username)
	data := settings[key]
	if data == "" {
		return r
	}
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		klog.Warningf("provider: unmarshal settings %q for app %s/%s (user %q) failed: %v", key, app.Namespace, app.Name, username, err)
		return make(map[string]map[string]string)
	}
	return r
}

func parseAllowCIDRs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	cidrs := make([]string, 0, len(parts))
	for _, part := range parts {
		cidr := strings.TrimSpace(part)
		if cidr == "" {
			continue
		}
		cidrs = append(cidrs, cidr)
	}
	sort.Strings(cidrs)
	return cidrs
}

func headscaleAllowedDomains(zone, username string) []string {
	if zone == "" || username == "" {
		return nil
	}
	return []string{"headscale." + zone, "headscale." + username + ".olares.local"}
}

func appendHeadscaleAllowedDomains(domains []string, zone, username, denyAll string) []string {
	if denyAll != "1" {
		return domains
	}
	return append(domains, headscaleAllowedDomains(zone, username)...)
}

func isSSLConfigMap(cm *corev1.ConfigMap, namespacePrefix string) bool {
	return strings.HasPrefix(cm.Namespace, namespacePrefix) && cm.Name == nameSSLConfigMapName
}

func isUserEnvLanguage(userEnv *sysv1alpha1.UserEnv) bool {
	return userEnv.Name == userEnvLanguage
}
