package access

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	admissionregv1 "k8s.io/api/admissionregistration/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestLeaseContenderCannotStartWriter(t *testing.T) {
	now := metav1.NewMicroTime(time.Now())
	clientset := fake.NewClientset(&coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Namespace: PolicyNamespace, Name: writerLease},
		Spec:       coordinationv1.LeaseSpec{HolderIdentity: ptr.To("current-pod"), LeaseDurationSeconds: ptr.To(int32(45)), AcquireTime: &now, RenewTime: &now},
	})
	lock := &resourcelock.LeaseLock{LeaseMeta: metav1.ObjectMeta{Namespace: PolicyNamespace, Name: writerLease},
		Client: clientset.CoordinationV1(), LockConfig: resourcelock.ResourceLockConfig{Identity: "contender"}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	wrote := make(chan struct{}, 1)
	if err := runElected(ctx, lock, func(context.Context) { wrote <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wrote:
		t.Fatal("non-holder started a policy writer")
	default:
	}
}

func TestAdmittedGuardsAreRequiredForProjection(t *testing.T) {
	ctx := context.Background()
	c := admissionGuardFixture(t)
	if err := guardsReady(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*admissionregv1.ValidatingAdmissionPolicyBindingSpec)
	}{
		{name: "non-blocking binding", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ValidationActions = []admissionregv1.ValidationAction{admissionregv1.Audit}
		}},
		{name: "restricted binding", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources = &admissionregv1.MatchResources{NamespaceSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"kubernetes.io/metadata.name": PolicyNamespace},
			}}
		}},
		{name: "unexpected parameter", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ParamRef = &admissionregv1.ParamRef{Name: "other-guard-parameter", ParameterNotFoundAction: ptr.To(admissionregv1.DenyAction)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := admissionGuardFixture(t)
			var binding admissionregv1.ValidatingAdmissionPolicyBinding
			if err := c.Get(ctx, client.ObjectKey{Name: requiredGuards[0]}, &binding); err != nil {
				t.Fatal(err)
			}
			tc.change(&binding.Spec)
			if err := c.Update(ctx, &binding); err != nil {
				t.Fatal(err)
			}
			if err := guardsReady(ctx, c); err == nil {
				t.Fatal("invalid admission policy binding approved projection")
			}
		})
	}
}

func TestProjectionWriterGuardBindsOnlyManagedObjects(t *testing.T) {
	const badMatch = "must match exactly the managed projections"
	const badLease = "is not bound to the writer Lease"
	for _, tc := range []struct {
		name   string
		change func(*admissionregv1.ValidatingAdmissionPolicyBindingSpec)
		want   string
	}{
		{name: "API server defaults", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.MatchPolicy = ptr.To(admissionregv1.Equivalent)
			spec.MatchResources.NamespaceSelector = &metav1.LabelSelector{}
		}},
		{name: "missing matching rules", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources = nil
		}, want: badMatch},
		{name: "missing selector", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ObjectSelector = nil
		}, want: badMatch},
		{name: "empty selector matches unrelated objects", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ObjectSelector = &metav1.LabelSelector{}
		}, want: badMatch},
		{name: "other owner", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ObjectSelector.MatchLabels[ManagedByLabel] = "another-writer"
		}, want: badMatch},
		{name: "additional object label", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ObjectSelector.MatchLabels["example.org/tenant"] = "alice"
		}, want: badMatch},
		{name: "object match expression", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ObjectSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "example.org/tenant", Operator: metav1.LabelSelectorOpExists}}
		}, want: badMatch},
		{name: "namespace filter", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.NamespaceSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": PolicyNamespace}}
		}, want: badMatch},
		{name: "namespace match expression", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.NamespaceSelector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "example.org/skip", Operator: metav1.LabelSelectorOpDoesNotExist}}}
		}, want: badMatch},
		{name: "include resource filter", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ResourceRules = []admissionregv1.NamedRuleWithOperations{{ResourceNames: []string{"one-grant"}}}
		}, want: badMatch},
		{name: "exclude resource bypass", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.ExcludeResourceRules = []admissionregv1.NamedRuleWithOperations{{ResourceNames: []string{"one-grant"}}}
		}, want: badMatch},
		{name: "nondefault match policy", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.MatchResources.MatchPolicy = ptr.To(admissionregv1.Exact)
		}, want: badMatch},
		{name: "binding name collision", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.PolicyName = requiredGuards[0]
		}, want: "has no deny binding"},
		{name: "lease name collision", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ParamRef.Name = "another-writer"
		}, want: badLease},
		{name: "lease namespace collision", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ParamRef.Namespace = "another-namespace"
		}, want: badLease},
		{name: "lease selector", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ParamRef.Selector = &metav1.LabelSelector{}
		}, want: badLease},
		{name: "missing lease allowed", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ParamRef.ParameterNotFoundAction = ptr.To(admissionregv1.AllowAction)
		}, want: badLease},
		{name: "missing lease action", change: func(spec *admissionregv1.ValidatingAdmissionPolicyBindingSpec) {
			spec.ParamRef.ParameterNotFoundAction = nil
		}, want: badLease},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := admissionGuardFixture(t)
			var binding admissionregv1.ValidatingAdmissionPolicyBinding
			if err := c.Get(ctx, client.ObjectKey{Name: writerGuard}, &binding); err != nil {
				t.Fatal(err)
			}
			tc.change(&binding.Spec)
			if err := c.Update(ctx, &binding); err != nil {
				t.Fatal(err)
			}
			err := guardsReady(ctx, c)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("guardsReady() = %v, want %q", err, tc.want)
			}
		})
	}
}

func admissionGuardFixture(t *testing.T) client.Client {
	t.Helper()
	manifest, err := os.Open("../../../app-gateway/.olares/config/cluster/deploy/access-admission-policies.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer manifest.Close()
	scheme := runtime.NewScheme()
	if err := admissionregv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	decoder := yaml.NewYAMLOrJSONDecoder(manifest, 4096)
	var objects []client.Object
	for {
		var object unstructured.Unstructured
		if err := decoder.Decode(&object); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		switch object.GetKind() {
		case "ValidatingAdmissionPolicy":
			var policy admissionregv1.ValidatingAdmissionPolicy
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &policy); err != nil {
				t.Fatal(err)
			}
			policy.Generation = 2
			policy.Status = admissionregv1.ValidatingAdmissionPolicyStatus{
				ObservedGeneration: policy.Generation, TypeChecking: &admissionregv1.TypeChecking{},
			}
			objects = append(objects, &policy)
		case "ValidatingAdmissionPolicyBinding":
			var binding admissionregv1.ValidatingAdmissionPolicyBinding
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, &binding); err != nil {
				t.Fatal(err)
			}
			objects = append(objects, &binding)
		}
	}
	return ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func TestLeaseHolderStopsItsWriterBeforeReturning(t *testing.T) {
	clientset := fake.NewClientset()
	lock := &resourcelock.LeaseLock{LeaseMeta: metav1.ObjectMeta{Namespace: PolicyNamespace, Name: writerLease},
		Client: clientset.CoordinationV1(), LockConfig: resourcelock.ResourceLockConfig{Identity: "holder-pod"}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- runElected(ctx, lock, func(writerCtx context.Context) {
			close(started)
			<-writerCtx.Done()
			close(stopped)
		})
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the lease holder did not start the writer")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("the runnable returned without draining the writer")
	}
	lease, err := clientset.CoordinationV1().Leases(PolicyNamespace).Get(context.Background(), writerLease, metav1.GetOptions{})
	if err != nil || lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != "holder-pod" {
		t.Fatalf("writer released its Lease before natural expiry: %v", err)
	}
}

func TestMissingPodIdentityBlocksCoordinatorStartup(t *testing.T) {
	if err := RunCoordinator(context.Background(), nil, nil, ""); err == nil {
		t.Fatal("a writer started without a Pod UID")
	}
}

func TestCancelledWriterCannotPublishProjection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c, u := bindingFixture(t, RouteModeDirect)
	b, err := readBinding(u)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.resolve(ctx, c); err != nil {
		t.Fatal(err)
	}
	plan, err := CompilePolicy(b.policy, true)
	if err != nil {
		t.Fatal(err)
	}
	objects, err := BuildLinkerdObjects(plan, b.policy)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := applyProjections(ctx, c, objects); err != context.Canceled {
		t.Fatalf("cancelled writer did not stop: %v", err)
	}
	mustAbsent(t, c, plan.AuthorizationPolicyName, b.policy.Namespace)
}
