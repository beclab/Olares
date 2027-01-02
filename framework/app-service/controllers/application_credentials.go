package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"github.com/beclab/Olares/framework/app-service/pkg/webhook/integrationtoken"
	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const integrationTokenRestartAnnotation = "app.bytetrade.io/integration-token-restart"

// declaredCredentials is what the install record allows the Application to ask
// for, or nil. Labels are not used because an app can edit its own workload.
func (r *ApplicationReconciler) declaredCredentials(ctx context.Context, app *appv1alpha1.Application) (*appv1alpha1.CredentialAccess, *appv1alpha1.ApplicationManager, error) {
	var am appv1alpha1.ApplicationManager
	if err := r.Get(ctx, client.ObjectKey{Name: app.Name}, &am); err != nil {
		return nil, nil, client.IgnoreNotFound(err)
	}
	want, err := credentialAccess(&am, app)
	if err != nil || want == nil {
		return nil, nil, err
	}
	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: app.Spec.Namespace}, &ns); err != nil {
		return nil, nil, client.IgnoreNotFound(err)
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil {
		return nil, nil, nil
	}
	want.Installation = string(ns.UID)
	return want, &am, nil
}

// syncCredentials publishes the declared credential requests on the Application.
// It reports whether a workload still has to settle before its pods can be checked.
func (r *ApplicationReconciler) syncCredentials(ctx context.Context, app *appv1alpha1.Application) (pending bool, err error) {
	want, am, err := r.declaredCredentials(ctx, app)
	if err != nil {
		return false, err
	}
	if !equality.Semantic.DeepEqual(app.Spec.Credentials, want) {
		next := app.DeepCopy()
		next.Spec.Credentials = want
		if err := r.Patch(ctx, next, client.MergeFrom(app)); err != nil {
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return false, fmt.Errorf("publish credential requests of %s: %w", app.Name, err)
		}
	}
	if want == nil {
		return false, nil
	}
	return r.deliverIntegrationToken(ctx, app.Spec.Namespace, want.ServiceAccount, am)
}

// deliverIntegrationToken restarts workloads whose pods predate the declaration.
// The token is mounted when a pod is created, and an upgrade that only adds the
// declaration leaves the pod template, and so the running pods, unchanged.
func (r *ApplicationReconciler) deliverIntegrationToken(ctx context.Context, namespace, account string, am *appv1alpha1.ApplicationManager) (pending bool, err error) {
	var deployments appsv1.DeploymentList
	var statefulSets appsv1.StatefulSetList
	var daemonSets appsv1.DaemonSetList
	var pods corev1.PodList
	for _, list := range []client.ObjectList{&deployments, &statefulSets, &daemonSets, &pods} {
		if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
			return false, err
		}
	}
	sum := sha256.Sum256([]byte(am.Spec.Config))
	record := hex.EncodeToString(sum[:8])

	complete := func(kind, name string) (bool, error) {
		done, err := meshinagent.WorkloadRolloutComplete(ctx, r.Client, meshinagent.WorkloadRef{Kind: kind, Namespace: namespace, Name: name})
		if errors.Is(err, meshinagent.ErrWorkloadGone) {
			return false, nil
		}
		return done, err
	}
	visit := func(obj client.Object, kind string, template *corev1.PodTemplateSpec, selector *metav1.LabelSelector, settled func() (bool, error)) error {
		// The marker allows one restart per install record, so a pod that still
		// comes up without the token cannot cause a restart loop.
		if template.Spec.ServiceAccountName != account || obj.GetDeletionTimestamp() != nil ||
			template.Annotations[integrationTokenRestartAnnotation] == record {
			return nil
		}
		match, err := metav1.LabelSelectorAsSelector(selector)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(pods.Items, func(p corev1.Pod) bool {
			return p.DeletionTimestamp == nil && match.Matches(labels.Set(p.Labels)) && !integrationtoken.Mounted(&p)
		}) {
			return nil
		}
		if am.Status.State != appv1alpha1.Running {
			pending = true
			return nil
		}
		done, err := settled()
		if err != nil {
			return err
		}
		if !done {
			pending = true
			return nil
		}
		base := obj.DeepCopyObject().(client.Object)
		if template.Annotations == nil {
			template.Annotations = map[string]string{}
		}
		template.Annotations[integrationTokenRestartAnnotation] = record
		if err := r.Patch(ctx, obj, client.MergeFrom(base)); err != nil {
			return fmt.Errorf("restart %s %s/%s for the integration token: %w", kind, namespace, obj.GetName(), err)
		}
		return nil
	}
	for i := range deployments.Items {
		d := &deployments.Items[i]
		if err := visit(d, "Deployment", &d.Spec.Template, d.Spec.Selector, func() (bool, error) { return complete("Deployment", d.Name) }); err != nil {
			return pending, err
		}
	}
	for i := range statefulSets.Items {
		s := &statefulSets.Items[i]
		if err := visit(s, "StatefulSet", &s.Spec.Template, s.Spec.Selector, func() (bool, error) { return complete("StatefulSet", s.Name) }); err != nil {
			return pending, err
		}
	}
	for i := range daemonSets.Items {
		d := &daemonSets.Items[i]
		settled := func() (bool, error) {
			st := d.Status
			return st.ObservedGeneration >= d.Generation && st.UpdatedNumberScheduled >= st.DesiredNumberScheduled && st.NumberReady >= st.DesiredNumberScheduled, nil
		}
		if err := visit(d, "DaemonSet", &d.Spec.Template, d.Spec.Selector, settled); err != nil {
			return pending, err
		}
	}
	return pending, nil
}

func credentialAccess(am *appv1alpha1.ApplicationManager, app *appv1alpha1.Application) (*appv1alpha1.CredentialAccess, error) {
	if am.Spec.Config == "" || am.Spec.AppName != app.Spec.Name || am.Spec.AppNamespace != app.Spec.Namespace {
		return nil, nil
	}
	var cfg appcfg.ApplicationConfig
	if err := appcfg.GetAppConfig(am, &cfg); err != nil {
		return nil, fmt.Errorf("read install record %s: %w", am.Name, err)
	}
	if len(cfg.Credentials) == 0 || cfg.ServiceAccountName == nil || *cfg.ServiceAccountName == "" {
		return nil, nil
	}
	return &appv1alpha1.CredentialAccess{
		ServiceAccount: *cfg.ServiceAccountName,
		Owner:          am.Spec.AppOwner,
		Shared:         cfg.IsShared(),
		Requests:       cfg.Credentials,
	}, nil
}
