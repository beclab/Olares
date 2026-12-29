package trafficpolicy

import (
	"context"
	"fmt"
	"strings"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

const (
	replicaPrefix = "olares-mesh-in-tls-"
	replicaLabel  = "gateway.olares.io/tls-replica"
	replicaGuard  = "retired-caller-keys.olares.io"
)

// ReplicaPin is persisted by the upgrader before the old writer is stopped.
// It never includes credential contents.
type ReplicaPin struct {
	Namespace, Name, Version string
	NamespaceUID, UID        types.UID
}

func replicaPin(ns *core.Namespace, s *core.Secret) (ReplicaPin, error) {
	viewer := s.Labels["gateway.olares.io/tls-viewer"]
	if ns.Name == "os-gateway" || ns.Name != s.Namespace || ns.DeletionTimestamp != nil || ns.UID == "" ||
		s.Type != core.SecretTypeTLS || viewer == "" || s.Name != replicaPrefix+viewer || s.UID == "" || s.ResourceVersion == "" || s.DeletionTimestamp != nil ||
		s.Labels[replicaLabel] != "true" || s.Annotations["gateway.olares.io/tls-content-hash"] == "" ||
		len(s.OwnerReferences) != 1 {
		return ReplicaPin{}, fmt.Errorf("unverified caller key in %s", ns.Name)
	}
	o := s.OwnerReferences[0]
	if o.APIVersion != "v1" || o.Kind != "Namespace" || o.Name != ns.Name || o.UID != ns.UID || ptr.Deref(o.Controller, false) {
		return ReplicaPin{}, fmt.Errorf("foreign caller key owner in %s", ns.Name)
	}
	return ReplicaPin{ns.Name, s.Name, s.ResourceVersion, ns.UID, s.UID}, nil
}

// Only labelled replicas are candidates. A matching name alone grants no authority.
func InventoryReplicas(ctx context.Context, k kubernetes.Interface) ([]ReplicaPin, error) {
	var pins []ReplicaPin
	opts := meta.ListOptions{LabelSelector: replicaLabel + "=true", Limit: 100}
	for {
		page, err := k.CoreV1().Secrets("").List(ctx, opts)
		if err != nil {
			return nil, err
		}
		for i := range page.Items {
			s := &page.Items[i]
			ns, err := k.CoreV1().Namespaces().Get(ctx, s.Namespace, meta.GetOptions{})
			if err != nil {
				return nil, err
			}
			pin, err := replicaPin(ns, s)
			if err != nil {
				return nil, err
			}
			pins = append(pins, pin)
		}
		if page.Continue == "" {
			return pins, nil
		}
		opts.Continue = page.Continue
	}
}

func usesReplica(p *core.PodSpec) bool {
	old := func(s string) bool { return strings.HasPrefix(s, replicaPrefix) }
	for _, v := range p.Volumes {
		if v.Secret != nil && old(v.Secret.SecretName) || v.CSI != nil && v.CSI.NodePublishSecretRef != nil && old(v.CSI.NodePublishSecretRef.Name) {
			return true
		}
		if v.Projected != nil {
			for _, s := range v.Projected.Sources {
				if s.Secret != nil && old(s.Secret.Name) {
					return true
				}
			}
		}
	}
	for _, s := range p.ImagePullSecrets {
		if old(s.Name) {
			return true
		}
	}
	env := func(vars []core.EnvVar, sources []core.EnvFromSource) bool {
		for _, v := range vars {
			if v.ValueFrom != nil && v.ValueFrom.SecretKeyRef != nil && old(v.ValueFrom.SecretKeyRef.Name) {
				return true
			}
		}
		for _, v := range sources {
			if v.SecretRef != nil && old(v.SecretRef.Name) {
				return true
			}
		}
		return false
	}
	for _, cs := range [][]core.Container{p.InitContainers, p.Containers} {
		for _, c := range cs {
			if env(c.Env, c.EnvFrom) {
				return true
			}
		}
	}
	for _, c := range p.EphemeralContainers {
		if env(c.Env, c.EnvFrom) {
			return true
		}
	}
	return false
}

// Do not ignore terminating pods or scaled-down controllers. A stale template
// can recreate a mount after the last live replica has gone away.
func CheckReplicaDrain(ctx context.Context, k kubernetes.Interface, ns string) error {
	if ns == "" {
		return fmt.Errorf("namespace required")
	}
	list := meta.ListOptions{}
	pods, err := k.CoreV1().Pods(ns).List(ctx, list)
	if err != nil {
		return err
	}
	check := func(name string, p *core.PodSpec) error {
		if usesReplica(p) {
			return fmt.Errorf("caller key still referenced by %s/%s", ns, name)
		}
		return nil
	}
	for i := range pods.Items {
		o := &pods.Items[i]
		if err := check(o.Name, &o.Spec); err != nil {
			return err
		}
	}

	Deployments, err := k.AppsV1().Deployments(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range Deployments.Items {
		o := &Deployments.Items[i]
		if err := check(o.Name, &o.Spec.Template.Spec); err != nil {
			return err
		}
	}

	StatefulSets, err := k.AppsV1().StatefulSets(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range StatefulSets.Items {
		o := &StatefulSets.Items[i]
		if err := check(o.Name, &o.Spec.Template.Spec); err != nil {
			return err
		}
	}

	DaemonSets, err := k.AppsV1().DaemonSets(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range DaemonSets.Items {
		o := &DaemonSets.Items[i]
		if err := check(o.Name, &o.Spec.Template.Spec); err != nil {
			return err
		}
	}

	ReplicaSets, err := k.AppsV1().ReplicaSets(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range ReplicaSets.Items {
		o := &ReplicaSets.Items[i]
		if err := check(o.Name, &o.Spec.Template.Spec); err != nil {
			return err
		}
	}

	Jobs, err := k.BatchV1().Jobs(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range Jobs.Items {
		o := &Jobs.Items[i]
		if err := check(o.Name, &o.Spec.Template.Spec); err != nil {
			return err
		}
	}

	CronJobs, err := k.BatchV1().CronJobs(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range CronJobs.Items {
		o := &CronJobs.Items[i]
		if err := check(o.Name, &o.Spec.JobTemplate.Spec.Template.Spec); err != nil {
			return err
		}
	}

	rc, err := k.CoreV1().ReplicationControllers(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range rc.Items {
		o := &rc.Items[i]
		if o.Spec.Template != nil {
			if err := check(o.Name, &o.Spec.Template.Spec); err != nil {
				return err
			}
		}
	}
	return nil
}

// Confirm that the API server enforces the replacement policy.
// A webhook timeout, generic rejection or a positive dry-run does not count.
func verifyReplicaGuard(ctx context.Context, k kubernetes.Interface, ns string) error {
	api := k.AdmissionregistrationV1()
	p, err := api.ValidatingAdmissionPolicies().Get(ctx, replicaGuard, meta.GetOptions{})
	if err != nil {
		return err
	}
	b, err := api.ValidatingAdmissionPolicyBindings().Get(ctx, replicaGuard, meta.GetOptions{})
	if err != nil {
		return err
	}
	if p.DeletionTimestamp != nil || b.DeletionTimestamp != nil || p.Generation < 1 || p.Status.ObservedGeneration != p.Generation ||
		p.Spec.FailurePolicy == nil || *p.Spec.FailurePolicy != admission.Fail || b.Spec.PolicyName != p.Name ||
		len(b.Spec.ValidationActions) != 1 || b.Spec.ValidationActions[0] != admission.Deny || b.Spec.MatchResources != nil ||
		p.Status.TypeChecking != nil && len(p.Status.TypeChecking.ExpressionWarnings) != 0 {
		return fmt.Errorf("caller key policy inactive")
	}
	probe := &core.Pod{ObjectMeta: meta.ObjectMeta{GenerateName: "retirement-probe-", Namespace: ns}, Spec: core.PodSpec{
		Containers: []core.Container{{Name: "probe", Image: "registry.k8s.io/pause:3.10"}},
		Volumes:    []core.Volume{{Name: "probe", VolumeSource: core.VolumeSource{Secret: &core.SecretVolumeSource{SecretName: replicaPrefix + "probe"}}}},
	}}
	_, err = k.CoreV1().Pods(ns).Create(ctx, probe, meta.CreateOptions{DryRun: []string{meta.DryRunAll}})
	if !apierrors.IsForbidden(err) || !strings.Contains(err.Error(), replicaGuard) || !strings.Contains(err.Error(), "retired caller key") {
		return fmt.Errorf("caller key denial not confirmed in %s", ns)
	}
	return nil
}

// The caller must also verify that the release no longer runs a replica writer.
func RemoveReplica(ctx context.Context, k kubernetes.Interface, pin ReplicaPin) error {
	if pin.Namespace == "" || pin.Name == "" || pin.UID == "" || pin.NamespaceUID == "" || pin.Version == "" {
		return fmt.Errorf("missing caller key pin")
	}
	api := k.CoreV1().Secrets(pin.Namespace)
	s, err := api.Get(ctx, pin.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	ns, err := k.CoreV1().Namespaces().Get(ctx, pin.Namespace, meta.GetOptions{})
	if err != nil {
		return err
	}
	current, err := replicaPin(ns, s)
	if err != nil || current != pin {
		return fmt.Errorf("caller key changed in %s", pin.Namespace)
	}
	if err := verifyReplicaGuard(ctx, k, pin.Namespace); err != nil {
		return err
	}
	if err := CheckReplicaDrain(ctx, k, pin.Namespace); err != nil {
		return err
	}
	return api.Delete(ctx, pin.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &pin.UID, ResourceVersion: &pin.Version}})
}
