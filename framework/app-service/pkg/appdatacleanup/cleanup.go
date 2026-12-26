// Package appdatacleanup keeps an uninstall's Files cleanup until Files
// confirms the application directory was renamed or was already absent.
package appdatacleanup

import (
	"context"
	"fmt"
	"net/http"

	"github.com/beclab/Olares/framework/app-service/pkg/internal/meshhttp"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

const (
	namespace = "os-framework"
	labelKey  = "app.bytetrade.io/app-data-cleanup"
	ownerUID  = "applications.app.bytetrade.io/owner-uid"
)

// Record is the cleanup that must outlive the ApplicationManager.
type Record struct {
	Owner, App, UID, Userspace, Appcache string
}

func Name(owner, app string) string {
	return "app-cleanup-" + owner + "-" + app
}

// OwnerUIDAnnotation is stored on the ApplicationManager at install time.
func OwnerUIDAnnotation() string { return ownerUID }

func Save(ctx context.Context, kube kubernetes.Interface, rec Record) error {
	if err := valid(rec); err != nil {
		return err
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      Name(rec.Owner, rec.App),
			Namespace: namespace,
			Labels:    map[string]string{labelKey: "true"},
		},
		Data: map[string]string{
			"owner": rec.Owner, "app": rec.App, "uid": rec.UID,
			"userspace": rec.Userspace, "appcache": rec.Appcache,
		},
	}
	_, err := kube.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	if err != nil {
		klog.Errorf("app data cleanup record create failed owner=%s app=%s: %v", rec.Owner, rec.App, err)
	}
	return err
}

func Load(ctx context.Context, kube kubernetes.Interface, owner, app string) (*Record, error) {
	cm, err := kube.CoreV1().ConfigMaps(namespace).Get(ctx, Name(owner, app), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := Record{Owner: cm.Data["owner"], App: cm.Data["app"], UID: cm.Data["uid"], Userspace: cm.Data["userspace"], Appcache: cm.Data["appcache"]}
	if err := valid(rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// Finish asks Files to rename the directory, then drops the record.
func Finish(ctx context.Context, kube kubernetes.Interface, rec Record) error {
	if err := askFiles(ctx, rec); err != nil {
		return err
	}
	err := kube.CoreV1().ConfigMaps(namespace).Delete(ctx, Name(rec.Owner, rec.App), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		klog.Errorf("app data cleanup record delete failed owner=%s app=%s: %v", rec.Owner, rec.App, err)
	}
	return err
}

// Pending blocks a reinstall until Files confirms the previous directory.
func Pending(ctx context.Context, kube kubernetes.Interface, owner, app string) error {
	rec, err := Load(ctx, kube, owner, app)
	if err != nil || rec == nil {
		return err
	}
	if err := Finish(ctx, kube, *rec); err != nil {
		klog.Warningf("app data cleanup still pending owner=%s app=%s: %v", owner, app, err)
		return fmt.Errorf("application data cleanup is still running")
	}
	return nil
}

func askFiles(ctx context.Context, rec Record) error {
	url := "http://files-service.os-framework/api/system/tenants/" + rec.Owner + "/app-data/" + rec.App
	resp, err := meshhttp.New("files-server", "os-framework").R().SetContext(ctx).
		SetBody(map[string]string{"uid": rec.UID, "userspace": rec.Userspace, "appcache": rec.Appcache}).
		Delete(url)
	if err != nil {
		return fmt.Errorf("Files cleanup unavailable")
	}
	if resp.StatusCode() != http.StatusOK {
		return fmt.Errorf("Files cleanup failed (HTTP %d)", resp.StatusCode())
	}
	return nil
}

func valid(rec Record) error {
	if len(validation.IsDNS1123Label(rec.Owner)) != 0 || len(validation.IsDNS1123Label(rec.App)) != 0 || rec.UID == "" || rec.Userspace == "" {
		return fmt.Errorf("invalid app data cleanup record")
	}
	return nil
}
