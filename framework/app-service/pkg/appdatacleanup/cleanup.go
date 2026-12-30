// Package appdatacleanup keeps an uninstall's Files cleanup until Files
// confirms the application directory was renamed or was already absent.
package appdatacleanup

import (
	"context"
	"crypto/sha256"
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
)

// Record is the cleanup that must outlive the ApplicationManager.
type Record struct {
	Owner, App, UID, Userspace, Appcache string
}

func Name(owner, app string) string {
	return fmt.Sprintf("app-cleanup-%.40x", sha256.Sum256([]byte(owner+"/"+app)))
}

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
		existing, err := Load(ctx, kube, rec.Owner, rec.App)
		if err != nil {
			return err
		}
		if existing == nil || *existing != rec {
			return fmt.Errorf("conflicting cleanup record")
		}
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
	return decode(cm, owner, app)
}
func decode(cm *corev1.ConfigMap, owner, app string) (*Record, error) {
	if cm.Namespace != namespace || cm.DeletionTimestamp != nil || cm.Labels[labelKey] != "true" || cm.Name != Name(owner, app) || cm.Data["owner"] != owner || cm.Data["app"] != app {
		return nil, fmt.Errorf("untrusted cleanup record")
	}
	rec := Record{Owner: cm.Data["owner"], App: cm.Data["app"], UID: cm.Data["uid"], Userspace: cm.Data["userspace"], Appcache: cm.Data["appcache"]}
	if err := valid(rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// Finish asks Files to rename the directory, then drops the record.
func Finish(ctx context.Context, kube kubernetes.Interface, rec Record) error {
	return finish(ctx, kube, rec, askFiles)
}
func finish(ctx context.Context, kube kubernetes.Interface, rec Record, send func(context.Context, Record, string) error) error {
	api := kube.CoreV1().ConfigMaps(namespace)
	cm, err := api.Get(ctx, Name(rec.Owner, rec.App), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	live, err := decode(cm, rec.Owner, rec.App)
	if err != nil || *live != rec || cm.UID == "" || cm.ResourceVersion == "" {
		return fmt.Errorf("replaced cleanup record")
	}
	if err := send(ctx, rec, "http://files-service.os-framework"); err != nil {
		return err
	}
	err = api.Delete(ctx, cm.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cm.UID, ResourceVersion: &cm.ResourceVersion}})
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

func askFiles(ctx context.Context, rec Record, host string) error {
	if err := valid(rec); err != nil {
		return err
	}
	url := host + "/api/system/tenants/" + rec.Owner + "/app-data/" + rec.App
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
	if len(validation.IsDNS1123Label(rec.Owner)) != 0 || len(validation.IsDNS1123Label(rec.App)) != 0 || rec.UID == "" || len(validation.IsDNS1123Subdomain(rec.Userspace)) != 0 || rec.Appcache != "" && len(validation.IsDNS1123Subdomain(rec.Appcache)) != 0 {
		return fmt.Errorf("invalid app data cleanup record")
	}
	return nil
}

// RetryDeparted uses the immutable identity in the protected cleanup ledger.
// Never recover a path from a workload looked up by a recycled username.
func RetryDeparted(ctx context.Context, kube kubernetes.Interface, uid string) error {
	if uid == "" {
		return fmt.Errorf("missing owner UID")
	}
	opts := metav1.ListOptions{LabelSelector: labelKey + "=true", Limit: 128}
	for {
		page, err := kube.CoreV1().ConfigMaps(namespace).List(ctx, opts)
		if err != nil {
			return err
		}
		for i := range page.Items {
			cm := &page.Items[i]
			if cm.Data["uid"] != uid {
				continue
			}
			rec, err := decode(cm, cm.Data["owner"], cm.Data["app"])
			if err != nil {
				return err
			}
			if err := Finish(ctx, kube, *rec); err != nil {
				return err
			}
		}
		if page.Continue == "" {
			return nil
		}
		opts.Continue = page.Continue
	}
}
