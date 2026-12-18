package cert

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/beclab/Olares/daemon/internel/watcher"
	"github.com/beclab/Olares/daemon/pkg/cluster/state"
	"github.com/beclab/Olares/daemon/pkg/utils"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	kubeErr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
)

var _ watcher.Watcher = &userCertWatcher{}

type userCertWatcher struct {
}

func NewCertWatcher() *userCertWatcher {
	return &userCertWatcher{}
}

// Watch implements watcher.Watcher.
func (u *userCertWatcher) Watch(ctx context.Context) {

	if state.CurrentState.TerminusState != state.TerminusRunning {
		return
	}

	kubeClient, err := utils.GetKubeClient()
	if err != nil {
		klog.Error("failed to get kube client, ", err)
		return
	}

	users, err := utils.ListUsers(ctx)
	if err != nil {
		klog.Error("failed to list users, ", err)
		return
	}

	for _, user := range users {
		namespace := fmt.Sprintf("user-space-%s", user.GetName())
		config, err := kubeClient.CoreV1().ConfigMaps(namespace).Get(ctx, "zone-ssl-config", metav1.GetOptions{})
		if err != nil {
			klog.Error("failed to get user config map, ", err, ", namespace: ", namespace)
			continue
		}

		if expired, ok := config.Data["expired_at"]; ok {
			expiredTime, err := time.Parse("2006-01-02T15:04:05Z", expired)
			if err != nil {
				klog.Error("failed to parse expired_at, ", err)
				continue
			}

			// Check if the certificate will expire within five days.
			if expiredTime.Before(time.Now().Add(5 * 24 * time.Hour)) {
				klog.Info("user cert expired, ", user.GetName())
				err = createOrUpdateJob(ctx, kubeClient, namespace)
				if err != nil {
					klog.Error("failed to create or update job for user cert, ", err, ", namespace: ", namespace)
				} else {
					klog.Info("job created for user cert download, ", user.GetName(), ", namespace: ", namespace)
				}
			}
		}
	}
}

func createOrUpdateJob(ctx context.Context, kubeClient kubernetes.Interface, namespace string) error {
	mesh, err := hasCertRefreshServiceAccount(ctx, kubeClient, namespace)
	if err != nil {
		return err
	}
	currentJob, err := kubeClient.BatchV1().Jobs(namespace).Get(ctx, jobDownloadUserCert.Name, metav1.GetOptions{})
	if err != nil {
		if kubeErr.IsNotFound(err) {
			// Create the job if it does not exist
		} else {
			return fmt.Errorf("failed to get job: %w", err)
		}
	} else {
		// check the existing job
		if currentJob.Status.Active > 0 {
			klog.Info("job is still running, skip creating a new one")
			return nil
		}

		// If the job exists and has completed, delete it before creating a new one
		klog.Info("delete existing job: ", currentJob.Name)
		err = kubeClient.BatchV1().Jobs(namespace).
			Delete(ctx, currentJob.Name,
				metav1.DeleteOptions{PropagationPolicy: ptr.To(metav1.DeletePropagationBackground)})
		if err != nil {
			return fmt.Errorf("failed to delete job: %w", err)
		}
	}

	job := newDownloadUserCertJob(namespace, mesh)
	_, err = kubeClient.BatchV1().Jobs(job.Namespace).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("failed to create job: %w", err)
	}

	klog.Info("Job created: ", job.Name)
	return nil
}

const certRefreshServiceAccount = "bfl-cert-refresh"

func hasCertRefreshServiceAccount(ctx context.Context, kubeClient kubernetes.Interface, namespace string) (bool, error) {
	account, err := kubeClient.CoreV1().ServiceAccounts(namespace).Get(ctx, certRefreshServiceAccount, metav1.GetOptions{})
	if kubeErr.IsNotFound(err) {
		// The node daemon can be upgraded before the tenant's launcher.
		// Only the original unmeshed 1.12.9 StatefulSet may use the old Job.
		bfl, e := kubeClient.AppsV1().StatefulSets(namespace).Get(ctx, "bfl", metav1.GetOptions{})
		if e != nil {
			return false, fmt.Errorf("resolve launcher for certificate refresh: %w", e)
		}
		if bfl.UID != "" && bfl.DeletionTimestamp == nil && bfl.Spec.Template.Spec.ServiceAccountName == "bytetrade-controller" &&
			bfl.Spec.Template.Annotations["linkerd.io/inject"] == "" &&
			bfl.Annotations["meta.helm.sh/release-namespace"] == namespace && bfl.Annotations["meta.helm.sh/release-name"] == "launcher-"+strings.TrimPrefix(namespace, "user-space-") {
			return false, nil
		}
	}
	if err != nil {
		return false, fmt.Errorf("get BFL certificate refresh ServiceAccount: %w", err)
	}
	if account.DeletionTimestamp != nil || account.UID == "" {
		return false, fmt.Errorf("unavailable certificate refresh account in %s", namespace)
	}
	return true, nil
}

func newDownloadUserCertJob(namespace string, mesh bool) *batchv1.Job {
	job := jobDownloadUserCert.DeepCopy()
	job.Namespace = namespace
	if mesh {
		job.Spec.Template.Spec.ServiceAccountName = certRefreshServiceAccount
		job.Spec.Template.Labels = map[string]string{"app.kubernetes.io/name": certRefreshServiceAccount}
		job.Spec.Template.Annotations = map[string]string{
			"linkerd.io/inject":                             "enabled",
			"config.linkerd.io/default-inbound-policy":      "deny",
			"config.linkerd.io/proxy-enable-native-sidecar": "true",
		}
	}
	return job
}

var jobDownloadUserCert = batchv1.Job{
	ObjectMeta: metav1.ObjectMeta{
		Name: "download-user-cert",
	},
	Spec: batchv1.JobSpec{
		BackoffLimit: ptr.To[int32](5),
		Template: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{
				RestartPolicy: corev1.RestartPolicyOnFailure,
				Containers: []corev1.Container{
					{
						Name:  "download-user-cert",
						Image: "busybox:1.28",
						Command: []string{"wget",
							"--header",
							"X-FROM-CRONJOB: true",
							"-qS", "-O", "/dev/null",
							"http://bfl/bfl/backend/v1/re-download-cert",
						},
					},
				},
			},
		},
	},
}
