package access

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/beclab/Olares/framework/app-service/networkpolicy/rules"
	admissionregv1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	writerLease   = "olares-traffic-policy-writer"
	catalogConfig = "olares-app-access-catalog"
	writerGuard   = "olares-access-projection-writer"
)

var requiredGuards = []string{"olares-access-posture", "olares-access-grant-lifecycle", "olares-access-instance-registration", "olares-access-reviewed-authority", "olares-access-status-writer", "olares-mesh-policy-writer", writerGuard}

// RunCoordinator fences grant projection with the bound Pod identity and a namespaced Lease.
func RunCoordinator(ctx context.Context, cfg *rest.Config, scheme *runtime.Scheme, podUID string) error {
	if podUID == "" {
		return fmt.Errorf("POD_UID is required for the access policy writer")
	}
	return runWithWriter(ctx, cfg, scheme, podUID, runProjectionLoop)
}

func runWithWriter(ctx context.Context, cfg *rest.Config, scheme *runtime.Scheme, podUID string, run func(context.Context, client.Client)) error {
	bounded := rest.CopyConfig(cfg)
	bounded.Timeout = 5 * time.Second
	kube, err := kubernetes.NewForConfig(bounded)
	if err != nil {
		return err
	}
	cl, err := client.New(bounded, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	lock := &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Namespace: PolicyNamespace, Name: writerLease},
		Client:     kube.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{Identity: podUID},
	}
	return runElected(ctx, lock, func(leaderCtx context.Context) {
		run(leaderCtx, cl)
	})
}

// WithdrawOnly reuses the ordinary writer's bound Pod and Lease. It cannot
// approve requests or install any new permissions. Bootstrap may precede the
// optional access API and its namespaced Lease.
func WithdrawOnly(ctx context.Context, cfg *rest.Config, scheme *runtime.Scheme, podUID string) error {
	if podUID == "" {
		return fmt.Errorf("missing writer Pod UID")
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(accessGVK("AppAccessPolicyList"))
	if err = c.List(ctx, &list, client.InNamespace(PolicyNamespace)); err != nil {
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			return pruneAccessTransports(ctx, c, "", nil)
		}
		return err
	}
	if len(list.Items) == 0 {
		return pruneAccessTransports(ctx, c, "", nil)
	}
	once, cancel := context.WithCancel(ctx)
	defer cancel()
	var passErr = fmt.Errorf("withdrawal pending writer lease")
	err = runWithWriter(once, cfg, scheme, podUID, func(run context.Context, writer client.Client) {
		defer cancel()
		passErr = errors.Join(reconcilePolicyPass(run, writer, false), pruneAccessTransports(run, writer, "", nil))
	})
	return errors.Join(err, passErr)
}

func runElected(ctx context.Context, lock resourcelock.Interface, writer func(context.Context)) error {
	// Drain the previous writer before returning from the runnable. The
	// lease remains held until expiry rather than being released on cancel.
	var mu sync.Mutex
	stopped := false
	elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Lock: lock, LeaseDuration: 45 * time.Second, RenewDeadline: 15 * time.Second, RetryPeriod: 3 * time.Second,
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(leaderCtx context.Context) {
				mu.Lock()
				defer mu.Unlock()
				if !stopped {
					writer(leaderCtx)
				}
			},
			OnStoppedLeading: func() {},
		},
	})
	if err != nil {
		return err
	}
	elector.Run(ctx)
	mu.Lock()
	stopped = true
	mu.Unlock()
	if ctx.Err() == nil {
		return fmt.Errorf("access policy writer lost its lease")
	}
	return nil
}

func runProjectionLoop(ctx context.Context, c client.Client) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		var gateErr error
		if err := guardsReady(ctx, c); err != nil {
			gateErr = err
		} else {
			gateErr = checkCatalogWebhook(ctx, c)
		}
		if gateErr != nil {
			klog.Warningf("access policy writer is withholding grants: %v", gateErr)
		}
		err := reconcilePolicyPass(ctx, c, gateErr == nil)
		if gateErr == nil {
			err = errors.Join(err, SyncAccessTransports(ctx, c))
		} else {
			err = errors.Join(err, pruneAccessTransports(ctx, c, "", nil))
		}
		if err != nil && ctx.Err() == nil {
			klog.Warningf("access policy reconcile pass: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func guardsReady(ctx context.Context, c client.Client) error {
	for _, name := range requiredGuards {
		var policy admissionregv1.ValidatingAdmissionPolicy
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &policy); err != nil {
			return err
		}
		if policy.Spec.FailurePolicy == nil || *policy.Spec.FailurePolicy != admissionregv1.Fail ||
			policy.Status.ObservedGeneration != policy.Generation || policy.Status.TypeChecking == nil ||
			len(policy.Status.TypeChecking.ExpressionWarnings) != 0 {
			return fmt.Errorf("admission policy %s is not fail closed and type checked", name)
		}
		var binding admissionregv1.ValidatingAdmissionPolicyBinding
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &binding); err != nil {
			return err
		}
		if binding.Spec.PolicyName != name || !slices.Contains(binding.Spec.ValidationActions, admissionregv1.Deny) {
			return fmt.Errorf("admission policy %s has no deny binding", name)
		}
		if name == writerGuard {
			if !matchesWriterProjections(binding.Spec.MatchResources) {
				return fmt.Errorf("projection writer guard must match exactly the managed projections")
			}
			kind, ref := policy.Spec.ParamKind, binding.Spec.ParamRef
			if kind == nil || kind.APIVersion != "coordination.k8s.io/v1" || kind.Kind != "Lease" ||
				ref == nil || ref.Name != writerLease || ref.Namespace != PolicyNamespace || ref.Selector != nil ||
				ref.ParameterNotFoundAction == nil || *ref.ParameterNotFoundAction != admissionregv1.DenyAction {
				return fmt.Errorf("projection writer guard is not bound to the writer Lease")
			}
		} else {
			if binding.Spec.MatchResources != nil {
				return fmt.Errorf("admission policy %s has a restricted deny binding", name)
			}
			if policy.Spec.ParamKind != nil || binding.Spec.ParamRef != nil {
				return fmt.Errorf("unexpected parameter for %s", name)
			}
		}
	}
	return nil
}

func matchesWriterProjections(match *admissionregv1.MatchResources) bool {
	if match == nil || (match.MatchPolicy != nil && *match.MatchPolicy != admissionregv1.Equivalent) ||
		len(match.ResourceRules) != 0 || len(match.ExcludeResourceRules) != 0 {
		return false
	}
	// The API server defaults an omitted namespace selector to an empty selector.
	if selector := match.NamespaceSelector; selector != nil && (len(selector.MatchLabels) != 0 || len(selector.MatchExpressions) != 0) {
		return false
	}
	selector := match.ObjectSelector
	return selector != nil && len(selector.MatchLabels) == 1 && selector.MatchLabels[ManagedByLabel] == ManagedByAccessPolicy &&
		len(selector.MatchExpressions) == 0
}

func reconcilePolicyPass(ctx context.Context, c client.Client, ready bool) error {
	releaseRevision := rules.Pin()
	defer releaseRevision()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(accessGVK("AppAccessPolicyList"))
	if err := c.List(ctx, &list, client.InNamespace(PolicyNamespace)); err != nil {
		return err
	}
	var pending error
	// Withdrawal always precedes publication. A failing grant cannot keep
	// the remaining grants from being revoked during the same pass.
	for i := range list.Items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		u := &list.Items[i]
		if objectMap(u.Object, "spec", "binding", "systemRuleRef") != nil {
			continue
		}
		state := value(u.Object, "spec", "desiredState")
		if ready && state == DesiredActive && u.GetDeletionTimestamp().IsZero() {
			continue
		}
		var err error
		if !u.GetDeletionTimestamp().IsZero() || state == DesiredRevoked {
			var b boundPolicy
			b, err = readBinding(u)
			if err == nil {
				// Keep the separate transport worker and finalizer boundary. A
				// successful delete request is not a withdrawal receipt.
				err = errors.Join(b.withdraw(ctx, c), pruneAccessTransports(ctx, c, projectionOwner(b.policy), nil))
				if err == nil {
					err = ReconcileAccessPolicy(ctx, c, u, true)
				}
			}
		} else {
			var b boundPolicy
			if b, err = readBinding(u); err == nil {
				err = b.withdraw(ctx, c)
			}
		}
		if err != nil {
			pending = errors.Join(pending, fmt.Errorf("withdraw access policy %s: %w", u.GetName(), err))
		}
	}
	if !ready || pending != nil {
		return pending
	}
	blocked, err := checkDirectTargets(ctx, c, list.Items)
	if err != nil {
		return err
	}
	for i := range list.Items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		u := &list.Items[i]
		if objectMap(u.Object, "spec", "binding", "systemRuleRef") != nil {
			continue
		}
		if value(u.Object, "spec", "desiredState") != DesiredActive || !u.GetDeletionTimestamp().IsZero() {
			continue
		}
		if b, e := readBinding(u); e == nil && blocked[b.policy.ProjectionID] {
			continue
		}
		if err := ReconcileAccessPolicy(ctx, c, u, true); err != nil {
			klog.Warningf("reconcile access policy %s: %v", u.GetName(), err)
		}
	}
	var requests unstructured.UnstructuredList
	requests.SetGroupVersionKind(accessGVK("AppAccessRequestList"))
	if err := c.List(ctx, &requests, client.InNamespace(PolicyNamespace)); err != nil {
		return err
	}
	for i := range requests.Items {
		if err := issueInstallGrant(ctx, c, &requests.Items[i]); err != nil {
			klog.Warningf("resolve approved install request %s: %v", requests.Items[i].GetName(), err)
		}
	}
	return nil
}
