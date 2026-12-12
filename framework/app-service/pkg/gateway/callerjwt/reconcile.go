package callerjwt

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/observation"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	// JWTRefreshInterval re-issues caller JWT-SVIDs before MaxTTL expiry.
	JWTRefreshInterval = 30 * time.Minute
)

const (
	settingNeedsSharedAccess = "needsSharedAccess"
	settingSharedAppDeps     = "sharedAppDeps"
	settingClusterAppRef     = "clusterAppRef"
	settingAppRef            = "appRef"
	settingOptOutMesh        = "mesh-inject"
	// settingSharedCallerDecide is duplicated from meshinagent to avoid an import cycle.
	settingSharedCallerDecide = "gateway.olares.io/shared-caller-decide"
	managedByLabel            = "app.kubernetes.io/managed-by"
	managedByValue            = "app-service"
)

// IssuerReconciler issues per-app caller JWT secrets and publishes JWKS for gateway verification.
type IssuerReconciler struct {
	checkIngress func(context.Context) error
	Client       client.Client
	Scheme       *runtime.Scheme

	// initMu serializes ensureIssuer. The JWKS server's Start and the
	// controller's Reconcile both call it when the manager starts;
	// without the lock both built an issuer and wrote the JWKS objects
	// at once, and the losing write could stop the manager.
	initMu sync.Mutex
	issuer atomic.Pointer[Issuer]
}

// Reconcile ensures signing keys, JWKS service, and per-app JWT secrets.
func (r *IssuerReconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	if r == nil || r.Client == nil {
		return reconcile.Result{}, nil
	}
	if err := r.ensureIssuer(ctx); err != nil {
		return reconcile.Result{}, err
	}
	if req.Namespace == JWKSServiceNamespace && req.Name == IssuerKeysSecretName {
		if err := r.reloadIssuer(ctx); err != nil {
			return reconcile.Result{}, err
		}
		if err := r.reconcileJWKSSurface(ctx); err != nil {
			return reconcile.Result{}, err
		}
		return reconcile.Result{}, nil
	}
	app := &appv1alpha1.Application{}
	if err := r.Client.Get(ctx, req.NamespacedName, app); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	if err := r.reconcileApplication(ctx, app); err != nil {
		klog.Errorf("callerjwt: reconcile application %s/%s failed: %v", app.Namespace, app.Name, err)
		return reconcile.Result{}, err
	}
	if shouldIssueCallerJWT(app) {
		return reconcile.Result{RequeueAfter: JWTRefreshInterval}, nil
	}
	return reconcile.Result{}, nil
}

func (r *IssuerReconciler) reconcileApplication(ctx context.Context, app *appv1alpha1.Application) error {
	if app == nil || app.Spec.Namespace == "" {
		return nil
	}
	if !shouldIssueCallerJWT(app) {
		return deleteAppJWTSecret(ctx, r.Client, app.Spec.Namespace)
	}
	req := issueRequestFromApplication(app)
	if appcfg.IsShared(app) && strings.TrimSpace(req.Appid) == "" {
		err := fmt.Errorf("callerjwt: shared app requires spec.appid")
		klog.Errorf("caller_jwt_issue_fail app=%s ns=%s err=%v", app.Spec.Name, app.Spec.Namespace, err)
		RecordIssueFail(app.Spec.Namespace)
		return err
	}
	if !appcfg.IsShared(app) && strings.TrimSpace(req.ClientAppid) == "" {
		err := fmt.Errorf("callerjwt: ordinary caller requires spec.appid")
		klog.Errorf("caller_jwt_issue_fail app=%s ns=%s err=%v", app.Spec.Name, app.Spec.Namespace, err)
		RecordIssueFail(app.Spec.Namespace)
		return err
	}
	token, err := r.issuer.Load().Issue(req)
	if err != nil {
		klog.Warningf("caller_jwt_issue_fail app=%s ns=%s err=%v", app.Spec.Name, app.Spec.Namespace, err)
		return err
	}
	if err := upsertAppJWTSecret(ctx, r.Client, r.Scheme, app, token); err != nil {
		return err
	}
	if appcfg.IsShared(app) {
		klog.V(1).Infof("caller_jwt_issued_all shared=true ns=%s app=%s", app.Spec.Namespace, app.Spec.Name)
	} else {
		klog.V(1).Infof("caller jwt issued app=%s ns=%s", app.Spec.Name, app.Spec.Namespace)
	}
	return nil
}

func (r *IssuerReconciler) ensureIssuer(ctx context.Context) error {
	r.initMu.Lock()
	defer r.initMu.Unlock()
	if r.issuer.Load() != nil {
		return nil
	}
	ring, err := loadOrCreateKeyRing(ctx, r.Client)
	if err != nil {
		return err
	}
	issuer, err := NewIssuer(ring)
	if err != nil {
		return err
	}
	r.issuer.Store(issuer)
	return r.reconcileJWKSSurface(ctx)
}

func (r *IssuerReconciler) reconcileJWKSSurface(ctx context.Context) error {
	if err := r.reconcileJWKSService(ctx); err != nil {
		return err
	}
	if err := r.reconcileJWKSIngressNP(ctx); err != nil {
		return err
	}
	return r.reconcileJWKSTrust(ctx)
}

func (r *IssuerReconciler) reloadIssuer(ctx context.Context) error {
	ring, err := loadOrCreateKeyRing(ctx, r.Client)
	if err != nil {
		return err
	}
	issuer, err := NewIssuer(ring)
	if err != nil {
		return err
	}
	r.issuer.Store(issuer)
	return nil
}

func (r *IssuerReconciler) reconcileJWKSService(ctx context.Context) error {
	if r.issuer.Load() == nil {
		return nil
	}
	portName, targetPort := JWKSListenPort()
	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      JWKSServiceName,
			Namespace: JWKSServiceNamespace,
			Labels: map[string]string{
				managedByLabel: managedByValue,
			},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{
				"tier": "app-service",
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "https",
					Port:       jwksServicePort,
					TargetPort: intstr.FromString(portName),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
	_ = targetPort

	key := types.NamespacedName{Name: JWKSServiceName, Namespace: JWKSServiceNamespace}
	return retryOnWriteRace(func() error {
		current := &corev1.Service{}
		err := r.Client.Get(ctx, key, current)
		switch {
		case apierrors.IsNotFound(err):
			return r.Client.Create(ctx, desired.DeepCopy())
		case err != nil:
			return err
		default:
			current.Spec.Selector = desired.Spec.Selector
			current.Spec.Ports = desired.Spec.Ports
			if current.Labels == nil {
				current.Labels = map[string]string{}
			}
			current.Labels[managedByLabel] = managedByValue
			return r.Client.Update(ctx, current)
		}
	})
}

// Issuer returns the reconciler signing issuer after keys are loaded.
func (r *IssuerReconciler) Issuer() *Issuer {
	if r == nil {
		return nil
	}
	return r.issuer.Load()
}

// SetupWithManager registers the issuer reconciler and JWKS HTTPS server.
// Do not touch the API/cache here: controller-runtime cache is not started
// until mgr.Start, and eager ensureIssuer caused CrashLoopBackOff (P8).
func (r *IssuerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r == nil {
		return nil
	}
	if r.Client == nil {
		r.Client = mgr.GetClient()
	}
	if r.Scheme == nil {
		r.Scheme = mgr.GetScheme()
	}
	kube, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		return err
	}
	r.checkIngress = func(ctx context.Context) error { return observation.Wait(ctx, kube, "jwks", "") }
	if err := mgr.Add(&JWKSServer{Reconciler: r}); err != nil {
		return fmt.Errorf("add jwks server: %w", err)
	}
	return ctrl.NewControllerManagedBy(mgr).
		Named("caller-jwt-issuer").
		For(&appv1alpha1.Application{}).
		Complete(r)
}

// applicationDeclaresSharedAccess decides whether an ordinary (non-Shared) app
// gets a caller-jwt Secret: decide=true, named callee refs, or needsSharedAccess.
func applicationDeclaresSharedAccess(app *appv1alpha1.Application) bool {
	if app == nil || app.Spec.Settings == nil {
		return false
	}
	s := app.Spec.Settings
	if meshInjectOptedOut(s) {
		return false
	}
	if d := strings.TrimSpace(s[settingSharedCallerDecide]); strings.EqualFold(d, "false") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(s[settingSharedCallerDecide]), "true") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(s[settingNeedsSharedAccess]), "true") {
		return true
	}
	return hasNamedSharedCallee(s)
}

func meshInjectOptedOut(settings map[string]string) bool {
	if settings == nil {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(settings[settingOptOutMesh]))
	return v == "disabled" || v == "false"
}

func hasNamedSharedCallee(settings map[string]string) bool {
	if settings == nil {
		return false
	}
	if strings.TrimSpace(settings[settingSharedAppDeps]) != "" {
		return true
	}
	if strings.TrimSpace(settings[settingClusterAppRef]) != "" {
		return true
	}
	return strings.TrimSpace(settings[settingAppRef]) != ""
}

// shouldIssueCallerJWT reports whether caller-jwt must exist for this Application.
// Shared apps always issue: decide only controls mesh-in inject, not JWT issuance.
// Ordinary apps issue when they declare shared access.
func shouldIssueCallerJWT(app *appv1alpha1.Application) bool {
	if app == nil {
		return false
	}
	if appcfg.IsShared(app) {
		return true
	}
	return applicationDeclaresSharedAccess(app)
}

func issueRequestFromApplication(app *appv1alpha1.Application) IssueRequest {
	sa := strings.TrimSpace(app.Spec.Name)
	if app.Spec.Settings != nil {
		if v := strings.TrimSpace(app.Spec.Settings["serviceAccountName"]); v != "" {
			sa = v
		}
	}
	req := IssueRequest{
		Namespace:          app.Spec.Namespace,
		ServiceAccountName: sa,
		AppRef:             app.Spec.Name,
		SharedTargets:      sharedAliasTargets(app),
	}
	if appcfg.IsShared(app) {
		// Shared callers authenticate as appid; do not put the user Owner into viewer.
		req.Appid = strings.TrimSpace(app.Spec.Appid)
		return req
	}
	req.Viewer = strings.TrimSpace(app.Spec.Owner)
	req.ClientAppid = strings.TrimSpace(app.Spec.Appid)
	return req
}

func sharedAliasTargets(app *appv1alpha1.Application) []string {
	owner := strings.TrimSpace(app.Spec.Owner)
	if len(validation.IsDNS1123Label(owner)) != 0 || !applicationDeclaresSharedAccess(app) {
		return nil
	}
	const edges = "gateway.olares.io/shared-caller-edges"
	var targets []string
	seen := map[string]bool{}
	var named bool
	for _, raw := range []string{app.Spec.Settings[settingClusterAppRef], app.Spec.Settings[settingSharedAppDeps], app.Spec.Settings[edges], app.Annotations[edges]} {
		named = named || strings.TrimSpace(raw) != ""
		for _, ref := range gateway.SplitClusterAppRefs(raw) {
			if seen[ref] || len(validation.IsDNS1123Label(ref)) != 0 || len(targets) >= 32 {
				continue
			}
			seen[ref] = true
			targets = append(targets, owner+"/"+ref)
		}
	}
	// Preserve platform-approved eligibility when no named edge constrains it.
	// Scope this existing Shared access to the workload's own tenant aliases.
	if !named && strings.EqualFold(strings.TrimSpace(app.Spec.Settings[settingSharedCallerDecide]), "true") {
		return []string{owner + "/@all"}
	}
	sort.Strings(targets)
	return targets
}

func upsertAppJWTSecret(ctx context.Context, c client.Client, scheme *runtime.Scheme, app *appv1alpha1.Application, token string) error {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      AppJWTSecretName,
			Namespace: app.Spec.Namespace,
			Labels: map[string]string{
				managedByLabel: managedByValue,
				"app":          app.Spec.Name,
			},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			AppJWTSecretDataKey: []byte(token),
		},
	}
	if scheme != nil && app.Namespace == app.Spec.Namespace {
		if err := ctrl.SetControllerReference(app, secret, scheme); err != nil {
			return err
		}
	}
	current := &corev1.Secret{}
	key := types.NamespacedName{Name: AppJWTSecretName, Namespace: app.Spec.Namespace}
	err := c.Get(ctx, key, current)
	switch {
	case apierrors.IsNotFound(err):
		return c.Create(ctx, secret)
	case err != nil:
		return err
	default:
		current.Data = secret.Data
		current.Labels = secret.Labels
		return c.Update(ctx, current)
	}
}

func deleteAppJWTSecret(ctx context.Context, c client.Client, namespace string) error {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: AppJWTSecretName, Namespace: namespace}
	if err := c.Get(ctx, key, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	return client.IgnoreNotFound(c.Delete(ctx, secret))
}

func loadOrCreateKeyRing(ctx context.Context, c client.Client) (KeyRing, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: IssuerKeysSecretName, Namespace: JWKSServiceNamespace}
	err := c.Get(ctx, key, secret)
	if apierrors.IsNotFound(err) {
		return createIssuerKeysSecret(ctx, c)
	}
	if err != nil {
		return KeyRing{}, err
	}
	return keyRingFromSecret(secret)
}

func createIssuerKeysSecret(ctx context.Context, c client.Client) (KeyRing, error) {
	active, err := GenerateKeyPair()
	if err != nil {
		return KeyRing{}, err
	}
	prev, err := GenerateKeyPair()
	if err != nil {
		return KeyRing{}, err
	}
	ring := KeyRing{Active: active, Previous: &prev}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      IssuerKeysSecretName,
			Namespace: JWKSServiceNamespace,
			Labels: map[string]string{
				managedByLabel: managedByValue,
			},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			SigningKeyPEM:    encodePrivateKeyPEM(active),
			SigningKeyIDKey:  []byte(active.KID),
			PreviousKeyPEM:   encodePrivateKeyPEM(prev),
			PreviousKeyIDKey: []byte(prev.KID),
		},
	}
	if err := c.Create(ctx, secret); err != nil {
		return KeyRing{}, err
	}
	return ring, nil
}

func keyRingFromSecret(secret *corev1.Secret) (KeyRing, error) {
	if secret == nil || secret.Data == nil {
		return KeyRing{}, fmt.Errorf("callerjwt: issuer keys secret is empty")
	}
	active, err := KeyPairFromPEM(secret.Data[SigningKeyPEM], string(secret.Data[SigningKeyIDKey]))
	if err != nil {
		return KeyRing{}, err
	}
	ring := KeyRing{Active: active}
	if pemBytes := secret.Data[PreviousKeyPEM]; len(pemBytes) > 0 {
		prev, err := KeyPairFromPEM(pemBytes, string(secret.Data[PreviousKeyIDKey]))
		if err != nil {
			return KeyRing{}, err
		}
		ring.Previous = &prev
	}
	return ring, nil
}

func encodePrivateKeyPEM(pair KeyPair) []byte {
	if pair.PrivateKey == nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(pair.PrivateKey),
	})
}
