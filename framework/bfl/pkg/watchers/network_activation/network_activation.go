package network_activation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"

	"bytetrade.io/web3os/bfl/internal/log"
	"bytetrade.io/web3os/bfl/pkg/apis/iam/v1alpha1/operator"
	settingsv1alpha1 "bytetrade.io/web3os/bfl/pkg/apis/settings/v1alpha1"
	v1alpha1client "bytetrade.io/web3os/bfl/pkg/client/clientset/v1alpha1"
	"bytetrade.io/web3os/bfl/pkg/constants"
	"bytetrade.io/web3os/bfl/pkg/utils"
	"bytetrade.io/web3os/bfl/pkg/utils/certmanager"
	"bytetrade.io/web3os/bfl/pkg/utils/wizard"
	"bytetrade.io/web3os/bfl/pkg/watchers"

	iamV1alpha2 "github.com/beclab/api/iam/v1alpha2"
	appsv1 "k8s.io/api/apps/v1"
	batchV1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	batchapply "k8s.io/client-go/applyconfigurations/batch/v1"
	applyCorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	applyMetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
	"k8s.io/utils/pointer"
)

var GVR = schema.GroupVersionResource{Group: iamV1alpha2.SchemeGroupVersion.Group, Version: iamV1alpha2.SchemeGroupVersion.Version, Resource: iamV1alpha2.ResourcesPluralUser}

type Subscriber struct {
	*watchers.Watchers
	client v1alpha1client.ClientInterface
}

func NewSubscriber(w *watchers.Watchers) *Subscriber {
	return &Subscriber{Watchers: w}
}

func (s *Subscriber) WithKubeConfig(config *rest.Config) *Subscriber {
	c, _ := v1alpha1client.NewKubeClient(config)
	s.client = c
	return s
}

func (s *Subscriber) Handler() cache.ResourceEventHandler {
	handle := func(obj interface{}) {
		s.Watchers.Enqueue(watchers.EnqueueObj{Subscribe: s, Obj: obj, Action: watchers.UPDATE})
	}
	return cache.FilteringResourceEventHandler{
		FilterFunc: func(obj interface{}) bool {
			u, ok := obj.(*iamV1alpha2.User)
			if !ok || u == nil {
				klog.Error("not user resource, invalid obj")
				return false
			}
			if u.Name != constants.Username {
				return false
			}
			return isNetworkActivating(u) || reconcileExistingEntry(u) || completedWizard(u)
		},
		Handler: cache.ResourceEventHandlerFuncs{
			AddFunc:    handle,
			UpdateFunc: func(_, newObj interface{}) { handle(newObj) },
			DeleteFunc: func(_ interface{}) {},
		},
	}
}

func (s *Subscriber) Do(ctx context.Context, obj interface{}, _ watchers.Action) error {
	u, ok := obj.(*iamV1alpha2.User)
	if !ok {
		return fmt.Errorf("invalid object")
	}

	userOp, err := operator.NewUserOperatorWithContext(ctx)
	if err != nil {
		return fmt.Errorf("new user operator: %w", err)
	}
	current, err := userOp.GetUser(u.Name)
	if err != nil {
		return fmt.Errorf("get user failed: %w", err)
	}
	if current.UID != u.UID || current.DeletionTimestamp != nil {
		return nil
	}
	var cleanupErr error
	if completedWizard(current) {
		cleanupErr = wizard.Cleanup(ctx, s.client.CtrlClient(), current.UID)
	}
	if reconcileExistingEntry(current) {
		// An upgrade must not rerun certificate issuance or the setup wizard.
		return errors.Join(s.ensureL4ProxyDeployment(ctx), cleanupErr)
	}
	if !isNetworkActivating(current) {
		return cleanupErr
	}

	terminusName := current.Annotations[constants.UserAnnotationTerminusNameKey]
	// this should never happen
	if terminusName == "" {
		// terminal failure: update status only
		return s.markFailed(ctx, current, "no terminus name found")
	}

	if err := s.ensureL4ProxyDeployment(ctx); err != nil {
		return err
	}

	proxyType := current.Annotations[constants.UserAnnotationReverseProxyType]
	if proxyType == "" {
		return fmt.Errorf("reverse proxy type not set yet: %w", constants.ErrNetworkPending)
	}
	if proxyType == constants.ReverseProxyTypeFRP || proxyType == constants.ReverseProxyTypeCloudflare {
		if err := s.waitDeploymentReadyOnce(ctx, constants.Namespace, settingsv1alpha1.ReverseProxyAgentDeploymentName, settingsv1alpha1.ReverseProxyAgentDeploymentReplicas); err != nil {
			return err
		}
	}

	cm := certmanager.NewCertManager(constants.TerminusName(terminusName))
	if err := cm.GenerateCert(); err != nil {
		return err
	}
	c, err := cm.DownloadCert()
	if err != nil {
		return err
	}

	if err := s.applyRenewCertCronJob(ctx, c.ExpiredAt); err != nil {
		return err
	}

	if err := s.applySSLConfigMap(ctx, c); err != nil {
		return err
	}

	if err := s.markSuccess(ctx, current, c.Zone); err != nil {
		return err
	}

	log.Info("Network activation completed, moved wizard status to wait_reset_password")
	return nil
}

func (s *Subscriber) markSuccess(ctx context.Context, user *iamV1alpha2.User, zone string) error {
	userOp, err := operator.NewUserOperatorWithContext(ctx)
	if err != nil {
		return err
	}
	return userOp.UpdateUser(user, []func(*iamV1alpha2.User){
		func(u *iamV1alpha2.User) {
			if !isNetworkActivating(u) {
				return
			}
			if u.Annotations == nil {
				u.Annotations = map[string]string{}
			}
			if zone != "" {
				u.Annotations[constants.UserAnnotationZoneKey] = zone
				u.Annotations[constants.UserAnnotationIsEphemeral] = "false"
			}
			u.Annotations[constants.UserTerminusWizardStatus] = string(constants.WaitResetPassword)
			u.Annotations[constants.UserTerminusWizardError] = ""
		},
	})
}

func reconcileExistingEntry(user *iamV1alpha2.User) bool {
	if user == nil || user.DeletionTimestamp != nil || user.Name != constants.Username || user.Name == "" ||
		os.Getenv("TRAFFIC_ENTRY_DEPLOYMENT_UID") == "" || user.Annotations[constants.UserAnnotationZoneKey] == "" ||
		user.Annotations[constants.UserAnnotationIsEphemeral] != "false" {
		return false
	}
	state := constants.WizardStatus(user.Annotations[constants.UserTerminusWizardStatus])
	return state == constants.WaitResetPassword || state == constants.Completed
}

func completedWizard(user *iamV1alpha2.User) bool {
	return user != nil && user.Name == constants.Username && user.DeletionTimestamp == nil &&
		user.Annotations[constants.UserTerminusWizardStatus] == string(constants.Completed)
}

func isNetworkActivating(user *iamV1alpha2.User) bool {
	if user == nil {
		return false
	}
	return user.Annotations[constants.UserTerminusWizardStatus] == string(constants.NetworkActivating)
}

func (s *Subscriber) markFailed(ctx context.Context, user *iamV1alpha2.User, errorMsg string) error {
	userOp, err := operator.NewUserOperatorWithContext(ctx)
	if err != nil {
		return err
	}
	return userOp.UpdateUser(user, []func(*iamV1alpha2.User){
		func(u *iamV1alpha2.User) {
			if !isNetworkActivating(u) {
				return
			}
			if u.Annotations == nil {
				u.Annotations = map[string]string{}
			}
			u.Annotations[constants.UserTerminusWizardStatus] = string(constants.NetworkActivateFailed)
			u.Annotations[constants.UserTerminusWizardError] = errorMsg
		},
	})
}

func (s *Subscriber) ensureL4ProxyDeployment(ctx context.Context) error {
	namespace := utils.EnvOrDefault("L4_PROXY_NAMESPACE", constants.OSSystemNamespace)
	serviceAccount := utils.EnvOrDefault("L4_PROXY_SERVICE_ACCOUNT", constants.L4ProxyServiceAccountName)
	portStr := utils.EnvOrDefault("L4_PROXY_LISTEN", constants.L4ListenSSLPort)
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid L4 port")
	}
	image, entry := os.LookupEnv("TRAFFIC_ENTRY_L4_IMAGE")
	if entry && (namespace != "os-network" || !entryImage.MatchString(image)) {
		return fmt.Errorf("invalid Entry deployment")
	}
	deployments := s.client.Kubernetes().AppsV1().Deployments(namespace)
	deploy, err := deployments.Get(ctx, settingsv1alpha1.L4ProxyDeploymentName, metav1.GetOptions{})
	if pin, upgrading := os.LookupEnv("TRAFFIC_ENTRY_DEPLOYMENT_UID"); upgrading {
		if err != nil {
			return err
		}
		if !entry || pin == "" || string(deploy.UID) != pin {
			return fmt.Errorf("L4 upgrade target changed")
		}
	}
	readOnly := os.Getenv("TRAFFIC_ENTRY_L4_READ_ONLY") == "true"
	if !readOnly && apierrors.IsNotFound(err) {
		apply := settingsv1alpha1.NewL4ProxyDeploymentApplyConfiguration(namespace, serviceAccount, port)
		if entry {
			pod := apply.Spec.Template.Spec
			pod.WithServiceAccountName(settingsv1alpha1.L4ProxyDeploymentName).WithAutomountServiceAccountToken(true)
			pod.Containers[0].WithImage(image).WithEnv(applyCorev1.EnvVar().WithName("TRAFFIC_ENTRY_MTLS").WithValue("true"))
		}
		if _, err = deployments.Apply(ctx, &apply, metav1.ApplyOptions{FieldManager: constants.ApplyPatchFieldManager}); err != nil {
			return fmt.Errorf("apply l4 proxy failed: %w", err)
		}
		return fmt.Errorf("l4 proxy applied, waiting for ready: %w", constants.ErrNetworkPending)
	}
	if err != nil {
		return err
	}
	if entry {
		changed, err := upgradeEntry(deploy, image)
		if err != nil {
			return err
		}
		if changed {
			if readOnly {
				return fmt.Errorf("waiting for the admin launcher to migrate L4")
			}
			if _, err = deployments.Update(ctx, deploy, metav1.UpdateOptions{}); err != nil {
				return err
			}
			return fmt.Errorf("waiting for L4 Entry rollout: %w", constants.ErrNetworkPending)
		}
		if deploy.Status.ObservedGeneration != deploy.Generation || deploy.Status.Replicas != settingsv1alpha1.L4ProxyDeploymentReplicas ||
			deploy.Status.UpdatedReplicas != deploy.Status.Replicas || deploy.Status.AvailableReplicas != deploy.Status.Replicas {
			return fmt.Errorf("stale L4 status: %w", constants.ErrNetworkPending)
		}
		return nil
	}
	return s.waitDeploymentReadyOnce(ctx, namespace, settingsv1alpha1.L4ProxyDeploymentName, settingsv1alpha1.L4ProxyDeploymentReplicas)
}

var entryTag = regexp.MustCompile("^beclab/l4-bfl-proxy:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")
var entryImage = regexp.MustCompile("^beclab/l4-bfl-proxy@sha256:[a-f0-9]{64}$")

// A legacy Deployment must still be the BFL-owned host-network proxy. Keep
// its resourceVersion so a concurrent upgrade cannot silently lose changes.
func upgradeEntry(d *appsv1.Deployment, image string) (bool, error) {
	name := settingsv1alpha1.L4ProxyDeploymentName
	p := &d.Spec.Template.Spec
	if d.Namespace != "os-network" || d.Name != name || d.UID == "" || d.ResourceVersion == "" || d.DeletionTimestamp != nil || d.Labels["app"] != name || d.Labels["tier"] != "bfl" ||
		!entryImage.MatchString(image) || !p.HostNetwork || len(p.Containers) != 1 || p.Containers[0].Name != "proxy" || len(p.Containers[0].Command) == 0 || p.Containers[0].Command[0] != "/l4-bfl-proxy" ||
		(p.ServiceAccountName != "os-network-internal" && p.ServiceAccountName != name) {
		return false, fmt.Errorf("unexpected L4 deployment")
	}
	c := &p.Containers[0]
	// The CLI owns image upgrades. Only migrate the selected release in place.
	if c.Image != image && (c.Image != os.Getenv("TRAFFIC_ENTRY_L4_TAG") || !entryTag.MatchString(c.Image) || c.Image == "beclab/l4-bfl-proxy:latest") {
		return false, fmt.Errorf("waiting for the release L4 image")
	}
	found := false
	for _, e := range c.Env {
		if e.Name == "TRAFFIC_ENTRY_MTLS" {
			if found || e.Value != "true" || e.ValueFrom != nil {
				return false, fmt.Errorf("invalid L4 Entry mode")
			}
			found = true
		}
	}
	if found && p.ServiceAccountName == name && p.AutomountServiceAccountToken != nil && *p.AutomountServiceAccountToken {
		return false, nil
	}
	if !found {
		c.Env = append(c.Env, corev1.EnvVar{Name: "TRAFFIC_ENTRY_MTLS", Value: "true"})
	}
	p.ServiceAccountName = name
	p.DeprecatedServiceAccount = name
	p.AutomountServiceAccountToken = pointer.Bool(true)
	return true, nil
}

func (s *Subscriber) waitDeploymentReadyOnce(ctx context.Context, ns, name string, replicas int32) error {
	dep, err := s.client.Kubernetes().AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if dep == nil || dep.Status.AvailableReplicas < replicas {
		return fmt.Errorf("deployment %s/%s not ready: %w", ns, name, constants.ErrNetworkPending)
	}
	return nil
}

func (s *Subscriber) applySSLConfigMap(ctx context.Context, c *certmanager.ResponseCert) error {
	cmApply := &applyCorev1.ConfigMapApplyConfiguration{
		TypeMetaApplyConfiguration: applyMetav1.TypeMetaApplyConfiguration{
			Kind:       pointer.String("ConfigMap"),
			APIVersion: pointer.String(corev1.SchemeGroupVersion.String()),
		},
		ObjectMetaApplyConfiguration: &applyMetav1.ObjectMetaApplyConfiguration{
			Name:      pointer.String(constants.NameSSLConfigMapName),
			Namespace: pointer.String(constants.Namespace),
		},
		Data: map[string]string{
			"zone":       c.Zone,
			"cert":       c.Cert,
			"key":        c.Key,
			"expired_at": c.ExpiredAt,
		},
	}
	_, err := s.client.Kubernetes().CoreV1().ConfigMaps(constants.Namespace).Apply(ctx, cmApply, metav1.ApplyOptions{FieldManager: constants.ApplyPatchFieldManager})
	return err
}

func (s *Subscriber) applyRenewCertCronJob(ctx context.Context, expiredAt string) error {
	parsedTime, err := time.Parse(certmanager.CertExpiredDateTimeLayout, expiredAt)
	if err != nil {
		return fmt.Errorf("parse expired time err, %v", err)
	}

	expiredTime := parsedTime.AddDate(0, 0, certmanager.DefaultAheadRenewalCertDays)
	schedule := fmt.Sprintf(certmanager.ReDownloadCertCronJobScheduleFormat, expiredTime.Minute(), expiredTime.Hour(), expiredTime.Day(), int(expiredTime.Month()))

	account, err := s.client.Kubernetes().CoreV1().ServiceAccounts(constants.Namespace).Get(ctx, certmanager.RefreshServiceAccount, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get BFL certificate refresh ServiceAccount: %w", err)
	}
	if account.DeletionTimestamp != nil || account.UID == "" {
		return fmt.Errorf("unavailable certificate refresh account in %s", constants.Namespace)
	}
	cronjob := renewCertCronJob(constants.Namespace, schedule)
	_, err = s.client.Kubernetes().BatchV1().CronJobs(constants.Namespace).Apply(ctx, cronjob, metav1.ApplyOptions{FieldManager: constants.ApplyPatchFieldManager})
	return err
}

func renewCertCronJob(namespace, schedule string) *batchapply.CronJobApplyConfiguration {
	forbidConcurrent := batchV1.ForbidConcurrent
	restartOnFailure := corev1.RestartPolicyOnFailure
	cronjob := batchapply.CronJob(certmanager.ReDownloadCertCronJobName, namespace)
	cronjob.Spec = &batchapply.CronJobSpecApplyConfiguration{
		ConcurrencyPolicy:       &forbidConcurrent,
		Schedule:                pointer.String(schedule),
		StartingDeadlineSeconds: pointer.Int64(3),
	}
	cronjob.Spec.JobTemplate = batchapply.JobTemplateSpec()
	cronjob.Spec.JobTemplate.Spec = batchapply.JobSpec()
	template := applyCorev1.PodTemplateSpec()
	cronjob.Spec.JobTemplate.Spec.Template = template
	template.WithLabels(map[string]string{"app.kubernetes.io/name": certmanager.RefreshServiceAccount}).
		WithAnnotations(map[string]string{
			"linkerd.io/inject":                             "enabled",
			"config.linkerd.io/default-inbound-policy":      "deny",
			"config.linkerd.io/proxy-enable-native-sidecar": "true",
		})
	template.Spec = applyCorev1.PodSpec().WithServiceAccountName(certmanager.RefreshServiceAccount)
	template.Spec.RestartPolicy = &restartOnFailure
	template.Spec.Containers = []applyCorev1.ContainerApplyConfiguration{{
		Name:  pointer.String("trigger"),
		Image: pointer.String("busybox:1.28"),
		Command: []string{
			"wget",
			"--header",
			"X-FROM-CRONJOB: true",
			"-qS", "-O", "/dev/null",
			fmt.Sprintf(certmanager.ReDownloadCertificateAPIFormat, namespace),
		},
	}}

	return cronjob
}
