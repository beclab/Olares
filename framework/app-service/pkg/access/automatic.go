package access

import (
	"context"
	"fmt"
	"reflect"
	"time"

	auth "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const ApprovalModeKey = Group + "/approval-mode"

// Automatic decisions require an explicit AppInstance match for every
// capability. Older catalogs without restrictions remain available for
// manual review. No request field can switch the approval mode.
func (app Application) automatic(approver types.UID, now time.Time) (map[string]any, error) {
	req := app.Request
	if approver == "" || now.IsZero() || !Current(req, "AppAccessRequest") {
		return nil, fmt.Errorf("invalid approval identity")
	}
	if _, ok, _ := unstructured.NestedFieldNoCopy(req.Object, "status", "decision"); ok {
		return nil, nil
	}
	if _, ok, _ := unstructured.NestedFieldNoCopy(req.Object, "status", "issuance"); ok {
		return nil, nil
	}
	expiry, err := time.Parse(time.RFC3339, stringAt(req, "spec", "expiresAt"))
	if err != nil || !now.Before(expiry) {
		return nil, nil
	}
	digest, err := app.Scope()
	if err != nil {
		return nil, err
	}
	defs, err := capabilityIndex(app.Set)
	if err != nil {
		return nil, err
	}
	names, _, _ := unstructured.NestedStringSlice(req.Object, "spec", "capabilities")
	for _, name := range names {
		if len(defs[name].sources) == 0 {
			return nil, nil
		}
	}
	return map[string]any{"outcome": "Approved", "approverUID": string(approver), "scopeDigest": fmt.Sprintf("%x", digest), "receiptRef": "auto-" + string(req.GetUID())}, nil
}

func (a Authority) liveApplication(ctx context.Context, r Registry, req *unstructured.Unstructured) (Application, error) {
	app, err := a.application(ctx, r, req)
	if err != nil {
		return Application{}, err
	}
	for _, i := range []Instance{app.Source, app.Target.Instance} {
		ns, err := r.Client.CoreV1().Namespaces().Get(ctx, i.Namespace, metav1.GetOptions{})
		if err != nil {
			return Application{}, err
		}
		if ns.UID != i.NamespaceUID || ns.DeletionTimestamp != nil {
			return Application{}, fmt.Errorf("stale namespace binding")
		}
		owner := ns.Labels["bytetrade.io/ns-owner"]
		if i.Namespace == app.Source.Namespace && i.Owner != "platform" && owner != app.Source.Owner || owner != "" && owner != app.Source.Owner {
			return Application{}, fmt.Errorf("source and target tenant mismatch")
		}
	}
	live, err := r.Receiver(ctx, app.Set, app.Target.NamespaceUID)
	if err != nil || !reflect.DeepEqual(live, app.Target) {
		return Application{}, fmt.Errorf("stale receiver binding")
	}
	return app, nil
}

// Reserve before Create. Retrying a lost response may only bind an existing
// policy matching the immutable request. Never recreate a lost policy.
func (r Registry) issue(ctx context.Context, app Application, approver types.UID, now time.Time) error {
	req := app.Request
	proof, err := decision(req)
	if err != nil {
		return err
	}
	want, err := app.Issue(proof, approver, now, nil)
	if err != nil {
		return err
	}
	var policy *unstructured.Unstructured
	switch stringAt(req, "status", "issuance", "phase") {
	case "":
		req, err = r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Reserved"})
		if err != nil {
			return err
		}
		if !sameObject(req, app.Request, "AppAccessRequest") || stringAt(req, "status", "issuance", "phase") != "Reserved" {
			return fmt.Errorf("lost request reservation")
		}
		policy, err = r.resource("appaccesspolicies").Create(ctx, want, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
	case "Reserved":
		policy, err = r.Read(ctx, "appaccesspolicies", want.GetName())
	default:
		return nil
	}
	if err != nil {
		return err
	}
	if !Current(policy, "AppAccessPolicy") || policy.GetName() != want.GetName() || !SameSpec(want, policy) {
		return fmt.Errorf("unresolved policy reservation for %s", req.GetName())
	}
	_, err = r.status(ctx, "appaccessrequests", req, "issuance", map[string]any{"phase": "Bound", "policyUID": string(policy.GetUID())})
	return err
}

type requestWorker struct {
	registry              Registry
	writer                string
	account, installation types.UID
}

func (w requestWorker) Reconcile(ctx context.Context, key reconcile.Request) (reconcile.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var done reconcile.Result
	r := w.registry
	req, err := r.Read(ctx, "appaccessrequests", key.Name)
	if err != nil || req == nil {
		return done, err
	}
	if !Current(req, "AppAccessRequest") || req.GetResourceVersion() == "" || key.Namespace != Namespace {
		return done, fmt.Errorf("invalid stored request")
	}
	now := time.Now()
	expires, err := time.Parse(time.RFC3339, stringAt(req, "spec", "expiresAt"))
	if err != nil || !now.Before(expires) {
		return done, err
	}
	outcome := stringAt(req, "status", "decision", "outcome")
	phase := stringAt(req, "status", "issuance", "phase")
	if w.writer == Approver && (outcome != "" || phase != "") || w.writer == Issuer && (outcome != "Approved" || phase != "" && phase != "Reserved") {
		return done, nil
	}
	a, err := r.Guarded(ctx, w.installation)
	if err != nil {
		return done, err
	}
	if w.account == "" || a.Writers[w.writer] != w.account {
		return done, fmt.Errorf("access writer identity changed")
	}
	if w.writer == Approver {
		control, err := r.Client.CoreV1().Namespaces().Get(ctx, Namespace, metav1.GetOptions{})
		if err != nil {
			return done, err
		}
		if control.UID != w.installation || control.DeletionTimestamp != nil || control.Labels[ManagedKey] != "true" {
			return done, fmt.Errorf("unmanaged approval scope")
		}
		if mode := control.Annotations[ApprovalModeKey]; mode != "" && mode != "automatic" {
			return done, nil
		}
	}
	app, err := a.liveApplication(ctx, r, req)
	if err != nil {
		return done, err
	}
	switch w.writer {
	case Approver:
		value, err := app.automatic(w.account, time.Now())
		if err != nil || value == nil {
			return done, err
		}
		_, err = r.status(ctx, "appaccessrequests", req, "decision", value)
		return done, err
	case Issuer:
		return done, r.issue(ctx, app, a.Writers[Approver], time.Now())
	default:
		return done, fmt.Errorf("unsupported access writer")
	}
}

// RunWriter uses the caller's own credentials. Neither writer can mint a
// token for the other or change the registration of an application.
func RunWriter(ctx context.Context, cfg *rest.Config, role string) error {
	if role != Approver && role != Issuer {
		return fmt.Errorf("unsupported access writer")
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	init, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	review, err := k.AuthenticationV1().SelfSubjectReviews().Create(init, &auth.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	user := review.Status.UserInfo
	if user.Username != "system:serviceaccount:"+Namespace+":"+role || user.UID == "" {
		return fmt.Errorf("expected dedicated access writer")
	}
	control, err := k.CoreV1().Namespaces().Get(init, Namespace, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if control.UID == "" || control.DeletionTimestamp != nil || control.Labels[ManagedKey] != "true" {
		return fmt.Errorf("missing access namespace")
	}
	worker := requestWorker{Registry{Client: k, Dynamic: dc}, role, types.UID(user.UID), control.UID}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Cache:   cache.Options{DefaultNamespaces: map[string]cache.Config{Namespace: {}}, ReaderFailOnMissingInformer: true},
		Metrics: metrics.Options{BindAddress: "0"}, HealthProbeBindAddress: "0",
	})
	if err != nil {
		return err
	}
	request := &unstructured.Unstructured{}
	request.SetAPIVersion(Group + "/" + Version)
	request.SetKind("AppAccessRequest")
	if err = ctrl.NewControllerManagedBy(mgr).Named(role).For(request).Complete(worker); err != nil {
		return err
	}
	return mgr.Start(ctx)
}
