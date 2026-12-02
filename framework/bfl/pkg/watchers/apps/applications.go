package apps

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"bytetrade.io/web3os/bfl/pkg/apis/iam/v1alpha1/operator"
	clientset "bytetrade.io/web3os/bfl/pkg/client/clientset/v1alpha1"
	"bytetrade.io/web3os/bfl/pkg/client/dynamic_client"
	"bytetrade.io/web3os/bfl/pkg/constants"
	"bytetrade.io/web3os/bfl/pkg/utils/certmanager"
	"bytetrade.io/web3os/bfl/pkg/watchers"
	appv1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	"github.com/pkg/errors"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
)

var GVR = schema.GroupVersionResource{
	Group: "app.bytetrade.io", Version: "v1alpha1", Resource: "applications",
}

type Subscriber struct {
	*watchers.Subscriber
	client        clientset.ClientInterface
	dynamicClient *dynamic_client.ResourceClient[appv1.Application]

	// latest holds the most recent Application seen by this watcher, keyed by
	// name.  Queued checks read from it instead of a separate informer cache,
	// which may lag behind the event that scheduled the check.
	latestMu sync.Mutex
	latest   map[string]*appv1.Application
}

// queueKey is deliberately value-based.  The shared watcher queue deduplicates
// equal items, while informer callbacks provide a new *Application on every
// update.  Queuing those pointers directly therefore lets one application
// build an unbounded number of independent retry chains.
type queueKey struct {
	Namespace string
	Name      string
}

// customDomainCheckInput is the subset of a custom domain configuration that
// can change the result of checkcname.  cname_status is intentionally absent:
// it is output written by this controller and must not trigger another check.
type customDomainCheckInput struct {
	ThirdPartyDomain  string
	CnameTarget       string
	CnameTargetStatus string
	ReverseProxyType  string
}

func (s *Subscriber) WithKubeConfig(config *rest.Config) *Subscriber {
	s.dynamicClient = dynamic_client.NewResourceClientOrDie[appv1.Application](GVR)
	s.client, _ = clientset.NewKubeClient(config)
	return s
}

func (s *Subscriber) HandleEvent() cache.ResourceEventHandler {
	return cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			app, ok := obj.(*appv1.Application)
			if !ok {
				klog.Error("not application resource, invalid obj")
				return false
			}

			if strings.HasPrefix(app.Namespace, "user-space-") || strings.HasPrefix(app.Namespace, "user-system-") {
				return false
			}

			return true
		},

		Handler: cache.ResourceEventHandlerFuncs{
			AddFunc: func(obj interface{}) {
				s.setLatest(obj)
				s.enqueue(obj)
			},
			DeleteFunc: func(obj interface{}) {
				s.deleteLatest(obj)
				eobj := watchers.EnqueueObj{
					Subscribe: s,
					Obj:       obj,
					Action:    watchers.DELETE,
				}
				s.Watchers.Enqueue(eobj)
			},
			UpdateFunc: func(oldObj, newObj interface{}) {
				s.setLatest(newObj)
				if !customDomainCheckInputChanged(oldObj, newObj) {
					return
				}
				s.enqueue(newObj)
			},
		},
	}
}

// customDomainCheckInputChanged prevents unrelated Application updates and
// this controller's cname_status write-back from scheduling a DNS check.
// If either object cannot be decoded, enqueue conservatively rather than
// risking a missed reconciliation.
func customDomainCheckInputChanged(oldObj, newObj interface{}) bool {
	oldApp, ok := oldObj.(*appv1.Application)
	if !ok {
		return true
	}
	newApp, ok := newObj.(*appv1.Application)
	if !ok {
		return true
	}

	oldInput, ok := customDomainCheckInputs(oldApp)
	if !ok {
		return true
	}
	newInput, ok := customDomainCheckInputs(newApp)
	if !ok {
		return true
	}
	return !reflect.DeepEqual(oldInput, newInput)
}

func customDomainCheckInputs(app *appv1.Application) (map[string]customDomainCheckInput, bool) {
	customDomains := app.EffectiveSettings(constants.Username)[constants.ApplicationCustomDomain]
	if customDomains == "" {
		return map[string]customDomainCheckInput{}, true
	}

	var domains map[string]map[string]string
	if err := json.Unmarshal([]byte(customDomains), &domains); err != nil {
		return nil, false
	}

	inputs := make(map[string]customDomainCheckInput, len(domains))
	for entrance, domain := range domains {
		inputs[entrance] = customDomainCheckInput{
			ThirdPartyDomain:  domain[constants.ApplicationThirdPartyDomain],
			CnameTarget:       domain[constants.ApplicationCustomDomainCnameTarget],
			CnameTargetStatus: domain[constants.ApplicationCustomDomainCnameTargetStatus],
			ReverseProxyType:  domain[constants.ApplicationReverseProxyType],
		}
	}
	return inputs, true
}

func (s *Subscriber) setLatest(obj interface{}) {
	app, ok := obj.(*appv1.Application)
	if !ok {
		return
	}
	s.latestMu.Lock()
	defer s.latestMu.Unlock()
	if s.latest == nil {
		s.latest = make(map[string]*appv1.Application)
	}
	s.latest[app.Name] = app
}

func (s *Subscriber) deleteLatest(obj interface{}) {
	app, ok := obj.(*appv1.Application)
	if !ok {
		return
	}
	s.latestMu.Lock()
	defer s.latestMu.Unlock()
	delete(s.latest, app.Name)
}

// getLatest returns a copy because checkCustomDomainStatus mutates the
// Application before writing it back.
func (s *Subscriber) getLatest(name string) (*appv1.Application, bool) {
	s.latestMu.Lock()
	defer s.latestMu.Unlock()
	app, ok := s.latest[name]
	if !ok {
		return nil, false
	}
	return app.DeepCopy(), true
}

// enqueue normalizes ADD and UPDATE to the same stable queue item.  Both
// actions run the same reconciliation path, and the latest Application seen
// by this watcher is used when the item is processed.
func (s *Subscriber) enqueue(obj interface{}) {
	app, ok := obj.(*appv1.Application)
	if !ok {
		klog.Error("not application resource, invalid obj")
		return
	}
	s.Watchers.Enqueue(watchers.EnqueueObj{
		Subscribe: s,
		Obj: queueKey{
			Namespace: app.Namespace,
			Name:      app.Name,
		},
		Action: watchers.UPDATE,
	})
}

func (s *Subscriber) Do(ctx context.Context, obj interface{}, action watchers.Action) error {
	var request *appv1.Application

	if key, ok := obj.(queueKey); ok {
		// A queued update may outlive its Application.  The desired state is
		// already reached, so do not create a permanent retry loop.
		if request, ok = s.getLatest(key.Name); !ok {
			return nil
		}
	} else {
		var ok bool
		request, ok = obj.(*appv1.Application)
		if !ok {
			return errors.New("invalid object")
		}
	}

	if !s.isOwnerApp(request) {
		return nil
	}

	klog.Infof("customdomain-status-check queue request: app: %s_%s, action: %d", request.Spec.Name, request.Spec.Namespace, action)

	switch action {
	case watchers.ADD, watchers.UPDATE:
		if err := s.checkCustomDomainStatus(request); err != nil {
			return fmt.Errorf("%s, app: %s-%s", err.Error(), request.Spec.Name, request.Spec.Namespace)
		}
	case watchers.DELETE:
		return s.removeCustomDomainRetry(request)
	}
	return nil
}

func (s *Subscriber) removeCustomDomainRetry(request *appv1.Application) error {
	backoff := wait.Backoff{
		Duration: 2 * time.Second,
		Factor:   2,
		Jitter:   0.1,
		Steps:    5,
	}

	var err = retry.OnError(backoff, func(err error) bool {
		return true
	}, func() error {
		return s.removeCustomDomainCnameData(request)
	})

	if err != nil {
		klog.Errorf("remove custom domain error: %v", err)
	}

	return nil
}

func (s *Subscriber) checkCustomDomainStatus(app *appv1.Application) error {
	var err error
	// For shared apps the customDomain blob lives in
	// Spec.UserSettings[constants.Username]; for v1/v2 it's still
	// Spec.Settings. EffectiveSettings hides the difference.
	effective := app.EffectiveSettings(constants.Username)
	customDomains, ok := effective[constants.ApplicationCustomDomain]
	if !ok || customDomains == "" {
		return nil
	}

	var customDomainsObj = make(map[string]map[string]string)
	if err = json.Unmarshal([]byte(customDomains), &customDomainsObj); err != nil {
		klog.Errorf("customdomain-status-check queue unmarshal custom domains error %+v", err)
		return nil
	}

	if len(customDomainsObj) == 0 {
		return nil
	}

	var existsPending bool
	var existsCustomDomain bool
	for _, customDomainObj := range customDomainsObj {
		var domainStatus string
		customDomainName := customDomainObj[constants.ApplicationThirdPartyDomain]
		customDomainCnameTargetStatus := customDomainObj[constants.ApplicationCustomDomainCnameTargetStatus]
		customDomainCnameStatus := customDomainObj[constants.ApplicationCustomDomainCnameStatus]

		if customDomainName == "" || customDomainCnameTargetStatus == constants.CustomDomainCnameStatusNotset ||
			(customDomainCnameTargetStatus == constants.CustomDomainCnameStatusSet && customDomainCnameStatus == constants.CustomDomainCnameStatusActive) {
			continue
		}

		existsCustomDomain = true
		domainStatus, err = s.checkStatus(customDomainName)
		if err != nil {
			break
		}

		if domainStatus == constants.CustomDomainCnameStatusEmpty ||
			domainStatus == constants.CustomDomainCnameStatusNotset ||
			domainStatus == constants.CustomDomainCnameStatusError {
			err = fmt.Errorf("app custom domain status check invalid: %s", domainStatus)
			break
		}
		customDomainObj[constants.ApplicationCustomDomainCnameStatus] = domainStatus
		if domainStatus == constants.CustomDomainCnameStatusPending ||
			domainStatus == constants.CustomDomainCnameStatusCertNotFound ||
			domainStatus == constants.CustomDomainCnameStatusCertInvalid {
			existsPending = true
		}
	}

	if !existsCustomDomain {
		return nil
	}

	if err != nil {
		return err
	}

	cdos, err := json.Marshal(customDomainsObj)
	if err != nil {
		return err
	}
	// Write back into the same slot we read from: shared → UserSettings[u],
	// v1/v2 → Spec.Settings.
	if appv1.IsShared(app) {
		if app.Spec.UserSettings == nil {
			app.Spec.UserSettings = make(map[string]map[string]string)
		}
		if app.Spec.UserSettings[constants.Username] == nil {
			app.Spec.UserSettings[constants.Username] = make(map[string]string)
		}
		app.Spec.UserSettings[constants.Username][constants.ApplicationCustomDomain] = string(cdos)
	} else {
		app.Spec.Settings[constants.ApplicationCustomDomain] = string(cdos)
	}
	if err = s.updateApp(app); err != nil {
		return err
	}
	if existsPending {
		return errors.New("app custom domain status check is pending")
	}
	return nil
}

func (s *Subscriber) updateApp(app *appv1.Application) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := s.dynamicClient.Update(ctx, app, metav1.UpdateOptions{})
	if err != nil {
		return err
	}
	return nil
}

func (s *Subscriber) checkStatus(domainName string) (string, error) {
	terminusName, err := s.getTerminusName()
	if err != nil {
		return constants.CustomDomainCnameStatusEmpty, err
	}
	cm := certmanager.NewCertManager(constants.TerminusName(terminusName))

	domainCnameStatus, err := cm.GetCustomDomainCnameStatus(domainName)
	if err != nil {
		return constants.CustomDomainCnameStatusError, nil
	}
	if !domainCnameStatus.Success {
		return constants.CustomDomainCnameStatusNotset, nil
	}

	reverseProxyType, err := s.getReverseProxyType()
	if err != nil {
		return "", errors.Wrap(err, "get reverse proxy type error")
	}

	if reverseProxyType == constants.ReverseProxyTypeFRP {
		return s.getStatusByCustomDomainCert(domainName)
	}

	cnameStatus, err := cm.GetCustomDomainOnCloudflare(domainName)
	if err != nil {
		errmsg := cm.GetCustomDomainErrorStatus(err)
		if errmsg != constants.CustomDomainCnameStatusNone {
			return constants.CustomDomainCnameStatusEmpty, err
		}

		_, err = cm.AddCustomDomainOnCloudflare(domainName)
		if err != nil {
			return constants.CustomDomainCnameStatusEmpty, err
		}
	}
	var sslStatus, hostnameStatus string = constants.CustomDomainCnameStatusPending, constants.CustomDomainCnameStatusPending
	if cnameStatus != nil {
		sslStatus = cnameStatus.SSLStatus
		hostnameStatus = cnameStatus.HostnameStatus
	}

	return s.mergeCnameStatus(sslStatus, hostnameStatus), nil
}

func (s *Subscriber) getStatusByCustomDomainCert(domainName string) (string, error) {
	certConfigMapName := fmt.Sprintf(constants.AppEntranceCertConfigMapNameTpl, domainName)
	certConfigMap, err := s.client.Kubernetes().CoreV1().ConfigMaps(constants.Namespace).Get(context.Background(), certConfigMapName, metav1.GetOptions{})
	if err != nil {
		if kerrors.IsNotFound(err) {
			return constants.CustomDomainCnameStatusCertNotFound, nil
		}
		return "", errors.Wrapf(err, "get cert configmap for custom domain %s error", domainName)
	}
	if certConfigMap.Data == nil {
		return constants.CustomDomainCnameStatusCertNotFound, nil
	}
	certData := certConfigMap.Data[constants.AppEntranceCertConfigMapCertKey]
	keyData := certConfigMap.Data[constants.AppEntranceCertConfigMapKeyKey]
	zone := certConfigMap.Data[constants.AppEntranceCertConfigMapZoneKey]
	if certData == "" || keyData == "" || zone == "" {
		return constants.CustomDomainCnameStatusCertNotFound, nil
	}
	sslErr := CheckSSLCertificate([]byte(certData), []byte(keyData), zone)
	if sslErr != nil {
		return constants.CustomDomainCnameStatusCertInvalid, nil
	}
	return constants.CustomDomainCnameStatusActive, nil
}

func CheckSSLCertificate(cert, key []byte, hostname string) error {
	block, _ := pem.Decode(cert)
	if block == nil {
		return errors.New("error decoding certificate PEM block")
	}
	pub, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return errors.Wrap(err, "certificate is invalid")
	}
	// verify hostname
	err = pub.VerifyHostname(hostname)
	if err != nil {
		return err
	}

	// verify certificate whether valid or expired
	currentTime := time.Now()
	if currentTime.Before(pub.NotBefore) {
		return errors.New("certificate is not yet valid")
	}
	if currentTime.After(pub.NotAfter) {
		return errors.New("certificate has expired")
	}

	block, _ = pem.Decode(key)
	if block == nil {
		return errors.New("error decoding private key PEM block")
	}

	hash := sha256.Sum256([]byte("hello"))

	switch block.Type {
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return fmt.Errorf("error parsing pkcs#8 private key: %v", err)
		}
		signature, err := rsa.SignPKCS1v15(rand.Reader, key.(*rsa.PrivateKey), crypto.SHA256, hash[:])
		if err != nil {
			return errors.New("failed to sign message")
		}
		rsaPub, ok := pub.PublicKey.(*rsa.PublicKey)
		if !ok {
			return errors.New("not RSA public key")
		}
		err = rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, hash[:], signature)
		if err != nil {
			return errors.New("certificate and private key not match")
		}
	case "EC PRIVATE KEY":
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return fmt.Errorf("error parsing ecdsa private key: %v", err)
		}

		r, s, err := ecdsa.Sign(rand.Reader, key, hash[:])
		if err != nil {
			return fmt.Errorf("ecdsa sign err: %v", err)
		}
		verified := ecdsa.Verify(pub.PublicKey.(*ecdsa.PublicKey), hash[:], r, s)
		if !verified {
			return errors.New("certificate and private key not match")
		}
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return fmt.Errorf("error parsing rsa private key: %v", err)
		}
		err = key.Validate()
		if err != nil {
			return fmt.Errorf("rsa private key failed validation: %v", err)
		}
		signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
		if err != nil {
			return errors.New("failed to sign message")
		}
		rsaPub, ok := pub.PublicKey.(*rsa.PublicKey)
		if !ok {
			return errors.New("not RSA public key")
		}
		err = rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, hash[:], signature)
		if err != nil {
			return errors.New("certificate and private key not match")
		}
	default:
		return fmt.Errorf("unknown private key type: %s", block.Type)
	}

	return nil
}

func (s *Subscriber) removeCustomDomainCnameData(app *appv1.Application) error {
	var terminusName, err = s.getTerminusName()
	if err != nil {
		return nil
	}

	// Reflect per-user storage when reading the customDomain blob so
	// we delete the right user's cloudflare CNAMEs on app delete.
	customDomainData := app.EffectiveSettings(constants.Username)[constants.ApplicationCustomDomain]
	if customDomainData == "" {
		return nil
	}

	var entrancesCustomDomain = make(map[string]map[string]interface{})
	if err = json.Unmarshal([]byte(customDomainData), &entrancesCustomDomain); err != nil {
		return nil
	}

	if len(entrancesCustomDomain) == 0 {
		return nil
	}

	cm := certmanager.NewCertManager(constants.TerminusName(terminusName))
	for _, entranceCustomDomain := range entrancesCustomDomain {
		customDomainName, ok := entranceCustomDomain[constants.ApplicationThirdPartyDomain]
		if !ok || customDomainName == nil {
			continue
		}

		var domainName = customDomainName.(string)
		if domainName == "" {
			continue
		}

		_, err = cm.DeleteCustomDomainOnCloudflare(domainName)
		if err != nil {
			break
		}
	}
	return err
}

func (s *Subscriber) mergeCnameStatus(sslStatus, hostnameStatus string) string {
	switch {
	case hostnameStatus == sslStatus && sslStatus == constants.CustomDomainCnameStatusActive:
		return constants.CustomDomainCnameStatusActive
	default:
		return constants.CustomDomainCnameStatusPending
	}
}

func (s *Subscriber) getTerminusName() (string, error) {
	op, err := operator.NewUserOperator()
	if err != nil {
		return "", err
	}
	user, err := op.GetUser("")
	if err != nil {
		return "", err
	}
	terminusName := op.GetTerminusName(user)
	if terminusName == "" {
		return "", errors.New("olares name not found")
	}
	return terminusName, nil
}

func (s *Subscriber) getReverseProxyType() (string, error) {
	op, err := operator.NewUserOperator()
	if err != nil {
		return "", err
	}
	return op.GetReverseProxyType()
}

// isOwnerApp reports whether this BFL instance should react to the given
// Application. For v1/v2 it's the legacy Spec.Owner check; for shared the CR
// is cluster-wide and every BFL instance is a stake-holder (each BFL
// manages its own user's per-user overlay).
func (s *Subscriber) isOwnerApp(app *appv1.Application) bool {
	if appv1.IsShared(app) {
		return true
	}
	return app.Spec.Owner == constants.Username
}
