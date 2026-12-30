package appinstaller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/access"
	"github.com/beclab/Olares/framework/app-service/pkg/appcfg"
	appapi "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	auth "k8s.io/api/authentication/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
)

// A provider name refers to a capability in a platform-published receiver
// catalog. A requesting chart may not publish or broaden that catalog.
func findCapability(sets []unstructured.Unstructured, ns, service, name string) (*unstructured.Unstructured, error) {
	var found *unstructured.Unstructured
	for j := range sets {
		set := &sets[j]
		target, err := access.PublishedReceiver(set)
		if err != nil || target.Namespace != ns || target.Service != service {
			continue
		}
		caps, _, _ := unstructured.NestedSlice(set.Object, "spec", "capabilities")
		for _, c := range caps {
			def, _ := c.(map[string]any)
			if def["name"] != name {
				continue
			}
			if found != nil {
				return nil, fmt.Errorf("ambiguous provider capability %s", name)
			}
			found = set
		}
	}
	if found == nil {
		return nil, fmt.Errorf("no published capability for %s/%s/%s", ns, service, name)
	}
	return found, nil
}

func (h *HelmOps) RegisterProviderAccess() error {
	var permissions []appcfg.ProviderPermission
	for _, entry := range ParseAppPermission(h.app.Permission) {
		if p, ok := entry.([]appcfg.ProviderPermission); ok {
			permissions = append(permissions, p...)
		}
	}
	if len(permissions) == 0 {
		if os.Getenv("TRAFFIC_INSTALLATION_UID") == "" {
			return nil
		}
		return h.clearProviderAccess()
	}
	if h.app.ServiceAccountName == nil || *h.app.ServiceAccountName == "" || *h.app.ServiceAccountName == "default" {
		return fmt.Errorf("provider requests require a dedicated account")
	}
	dc, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(h.ctx, 2*time.Minute)
	defer cancel()
	sets, err := dc.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appcapabilitysets"}).Namespace(access.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	if sets.GetContinue() != "" || sets.GetResourceVersion() == "" {
		return fmt.Errorf("incomplete capability inventory")
	}
	requested := map[string][]string{}
	targets := map[string]string{}
	pins := map[string]string{}
	generations := map[string]int64{}
	for _, p := range permissions {
		if len(p.PodSelectors) > 0 || p.AppName == "" || p.ProviderName == "" {
			return fmt.Errorf("provider permission requires a named capability")
		}
		ns := appcfg.ProviderPermissionNamespace(&p, h.app.OwnerName)
		target, err := findCapability(sets.Items, ns, p.AppName, p.ProviderName)
		if err != nil {
			return err
		}
		requested[target.GetName()] = append(requested[target.GetName()], p.ProviderName)
		targets[target.GetName()] = ns
		pins[target.GetName()] = string(target.GetUID())
		generations[target.GetName()] = target.GetGeneration()
	}
	// Use a short-lived credential restricted to creating registration requests.
	// The runtime never holds an approval or issuance credential.
	token, err := k.CoreV1().ServiceAccounts(access.Namespace).CreateToken(ctx, access.Registrar, &auth.TokenRequest{Spec: auth.TokenRequestSpec{ExpirationSeconds: ptr.To(int64(600))}}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	if token.Status.Token == "" {
		return fmt.Errorf("missing registrar identity")
	}
	config := rest.AnonymousClientConfig(h.kubeConfig)
	config.BearerToken = token.Status.Token
	registrar, err := dynamic.NewForConfig(config)
	if err != nil {
		return err
	}
	reqs := registrar.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appaccessrequests"}).Namespace(access.Namespace)
	return wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(ctx context.Context) (bool, error) {
		o, err := dc.Resource(access.Applications).Get(ctx, appapi.AppResourceName(h.app.AppName, h.app.Namespace), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		owner, _, _ := unstructured.NestedString(o.Object, "spec", "owner")
		if o.GetDeletionTimestamp() != nil || o.GetUID() == "" || owner != h.app.OwnerName {
			return false, fmt.Errorf("application registration mismatch")
		}
		ids := o.GetAnnotations()
		if ids[access.WorkloadKey] == "" || ids[access.AccountKey] == "" {
			return false, nil
		}
		if ids[access.AccountNameKey] != *h.app.ServiceAccountName {
			return false, fmt.Errorf("provider account mismatch")
		}
		revision, changed, err := providerRevision(o, requested, pins, generations)
		if err != nil {
			return false, err
		}
		if changed {
			if err = saveProviderRevision(ctx, dc.Resource(access.Applications), o, ids); err != nil {
				return false, err
			}
		}
		for set, names := range requested {
			generation := fmt.Sprint(generations[set])
			digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%s/%s/%q", o.GetUID(), ids[access.WorkloadKey], ids[access.AccountKey], pins[set], generation, names) + revision))
			req := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": access.Group + "/" + access.Version, "kind": "AppAccessRequest",
				"spec": map[string]any{"targetRef": set, "source": map[string]any{"application": h.app.AppName, "namespace": h.app.Namespace, "serviceAccount": *h.app.ServiceAccountName},
					"purpose": "Installed application provider access"},
			}}
			req.SetName(fmt.Sprintf("install-%x", digest[:20]))
			req.SetNamespace(access.Namespace)
			req.SetLabels(map[string]string{access.ReceiverNamespaceKey: targets[set]})
			req.SetAnnotations(map[string]string{access.RequestRevisionKey: revision, access.WorkloadKey: ids[access.WorkloadKey], access.AccountKey: ids[access.AccountKey], access.Group + "/source-uid": string(o.GetUID()), access.Group + "/target-uid": pins[set], access.TargetGenerationKey: generation})
			if err := unstructured.SetNestedStringSlice(req.Object, names, "spec", "capabilities"); err != nil {
				return false, err
			}
			_, err = reqs.Create(ctx, req, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
			if apierrors.IsForbidden(err) {
				return false, nil
			}
			if apierrors.IsAlreadyExists(err) {
				existing, err := dc.Resource(schema.GroupVersionResource{Group: access.Group, Version: access.Version, Resource: "appaccessrequests"}).Namespace(access.Namespace).Get(ctx, req.GetName(), metav1.GetOptions{})
				if err != nil {
					return false, err
				}
				if err = checkExistingRequest(existing, req); err != nil {
					return false, err
				}
				continue
			}
			if err != nil {
				return false, err
			}
		}
		return true, nil
	})
}

// Retries must observe the original authorization decision. Reuse is
// permitted only for the same pinned identities and authorization scope.
func checkExistingRequest(live, want *unstructured.Unstructured) error {
	invalid := fmt.Errorf("existing provider request %s cannot be reused", want.GetName())
	if live.GetUID() == "" || live.GetDeletionTimestamp() != nil || live.GetName() != want.GetName() || live.GetNamespace() != want.GetNamespace() {
		return invalid
	}
	for key, v := range want.GetAnnotations() {
		if v == "" || live.GetAnnotations()[key] != v {
			return invalid
		}
	}
	spec, found, err := unstructured.NestedMap(live.Object, "spec")
	if err != nil || !found {
		return invalid
	}
	expected, ok, err := unstructured.NestedMap(want.Object, "spec")
	if !ok || err != nil {
		return invalid
	}
	if !reflect.DeepEqual(spec, expected) {
		return invalid
	}
	outcome, _, err := unstructured.NestedString(live.Object, "status", "decision", "outcome")
	if err != nil || outcome != "" && outcome != "Approved" {
		return invalid
	}
	phase, _, err := unstructured.NestedString(live.Object, "status", "issuance", "phase")
	if err != nil || phase != "" && (outcome != "Approved" || phase != "Reserved" && phase != "Bound") {
		return invalid
	}
	return nil
}

// Bind an entire installation intent before submitting any requests. A reduced
// permission set invalidates the previous revision, even for unchanged Pods.
// A rollback receives a new revision and cannot revive an old approval.
func providerRevision(app *unstructured.Unstructured, requested map[string][]string, targets map[string]string, generations map[string]int64) (string, bool, error) {
	ids := app.GetAnnotations()
	if app.GetUID() == "" || app.GetResourceVersion() == "" || ids[access.WorkloadKey] == "" || ids[access.AccountKey] == "" {
		return "", false, fmt.Errorf("incomplete application identity")
	}
	for name, caps := range requested {
		slices.Sort(caps)
		requested[name] = slices.Compact(caps)
	}
	raw, err := json.Marshal([]any{app.GetUID(), ids[access.WorkloadKey], ids[access.AccountKey], requested, targets, generations})
	if err != nil {
		return "", false, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	if ids[access.RequestDigestKey] == digest && ids[access.RequestRevisionKey] != "" {
		return ids[access.RequestRevisionKey], false, nil
	}
	ids[access.RequestDigestKey] = digest
	ids[access.RequestRevisionKey] = fmt.Sprintf("%x", sha256.Sum256([]byte(digest+"/"+app.GetResourceVersion())))
	app.SetAnnotations(ids)
	return ids[access.RequestRevisionKey], true, nil
}

func (h *HelmOps) clearProviderAccess() error {
	dc, err := dynamic.NewForConfig(h.kubeConfig)
	if err != nil {
		return err
	}
	api := dc.Resource(access.Applications)
	app, err := api.Get(h.ctx, appapi.AppResourceName(h.app.AppName, h.app.Namespace), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	ids := app.GetAnnotations()
	if ids[access.RequestRevisionKey] == "" {
		return nil
	}
	owner, _, _ := unstructured.NestedString(app.Object, "spec", "owner")
	if owner != h.app.OwnerName || owner == "" || app.GetUID() == "" || app.GetResourceVersion() == "" {
		return fmt.Errorf("cannot remove foreign provider registration")
	}
	remaining := app.GetAnnotations()
	delete(remaining, access.RequestRevisionKey)
	delete(remaining, access.RequestDigestKey)
	app.SetAnnotations(remaining)
	return saveProviderRevision(h.ctx, api, app, ids)
}

// Status writers may race the install or withdrawal. Retry only the two
// registration annotations while the application and its previous intent match.
func saveProviderRevision(ctx context.Context, api dynamic.ResourceInterface, app *unstructured.Unstructured, previous map[string]string) error {
	desired := app.GetAnnotations()
	candidate := app
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if candidate == nil {
			live, err := api.Get(ctx, app.GetName(), metav1.GetOptions{})
			if err != nil {
				return err
			}
			if live.GetUID() != app.GetUID() || live.GetDeletionTimestamp() != nil || !reflect.DeepEqual(live.Object["spec"], app.Object["spec"]) {
				return fmt.Errorf("application changed during provider registration")
			}
			ids := live.GetAnnotations()
			for _, key := range []string{access.WorkloadKey, access.AccountKey, access.AccountNameKey, access.RequestRevisionKey, access.RequestDigestKey} {
				if ids[key] != previous[key] {
					return fmt.Errorf("provider identity or revision changed")
				}
			}
			for _, key := range []string{access.RequestRevisionKey, access.RequestDigestKey} {
				if v, ok := desired[key]; ok {
					ids[key] = v
				} else {
					delete(ids, key)
				}
			}
			live.SetAnnotations(ids)
			candidate = live
		}
		_, err := api.Update(ctx, candidate, metav1.UpdateOptions{})
		candidate = nil
		return err
	})
}
