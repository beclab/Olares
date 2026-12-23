package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"sync"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
)

// Admission deny error codes surfaced to the user (status message) and runbook.
const (
	codeTLSReplicaMountDenied     = "MESH_IN_TLS_REPLICA_MOUNT_DENIED"
	codeTLSReplicaLabelLookupFail = "MESH_IN_TLS_REPLICA_LABEL_LOOKUP_FAILED"
	codeTLSReplicaWebhookUnavail  = "MESH_IN_TLS_REPLICA_WEBHOOK_UNAVAILABLE"
)

// tls-replica mount-guard metric reason labels (denied counter). The set is
// exhaustive; webhook_unavailable is emitted by kube-apiserver via
// failurePolicy=Fail (handler never runs), declared here for completeness.
const (
	tlsReplicaDenyReasonNonD2Container    = "non_mesh_in_container"
	tlsReplicaDenyReasonWebhookUnavail    = "webhook_unavailable"
	tlsReplicaDenyReasonLabelLookupFailed = "label_lookup_failed"
)

// tls-replica mount-guard allow result labels (validated counter).
const (
	tlsReplicaAllowResultD2        = "allow_mesh_in"
	tlsReplicaAllowResultNoReplica = "allow_no_replica"
)

var tlsReplicaMountDeniedTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "app_service_d2_tls_replica_mount_denied_total",
		Help: "cross-tenant tls-replica private-key mount admission denials by reason",
	},
	[]string{"ns", "reason"},
)

var tlsReplicaMountValidatedTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "app_service_d2_tls_replica_mount_validated_total",
		Help: "tls-replica mount admission allows (legit d2 mount / no replica fast path)",
	},
	[]string{"result"},
)

func init() {
	prometheus.MustRegister(tlsReplicaMountDeniedTotal)
	prometheus.MustRegister(tlsReplicaMountValidatedTotal)
}

// recordTLSReplicaMountDenied increments the deny counter. The reason switch is
// exhaustive over the three frozen reasons; an unknown reason is rejected rather
// than collapsed into an "other" bucket (详设 §6.1 exhaustive contract).
func recordTLSReplicaMountDenied(ns, reason string) {
	switch reason {
	case tlsReplicaDenyReasonNonD2Container,
		tlsReplicaDenyReasonWebhookUnavail,
		tlsReplicaDenyReasonLabelLookupFailed:
	default:
		reason = tlsReplicaDenyReasonNonD2Container
	}
	tlsReplicaMountDeniedTotal.WithLabelValues(hashCallerNamespace(ns), reason).Inc()
}

// recordTLSReplicaMountValidated increments the allow counter.
func recordTLSReplicaMountValidated(result string) {
	tlsReplicaMountValidatedTotal.WithLabelValues(result).Inc()
}

// hashCallerNamespace returns a non-PII, low-cardinality digest of a caller
// namespace (which embeds <app>-<user>) for use as a metric label value.
func hashCallerNamespace(ns string) string {
	sum := sha256.Sum256([]byte(ns))
	return hex.EncodeToString(sum[:8])
}

// The issuer and replica controller own these names, including before the
// optional Secrets exist. Never fetch credentials to evaluate Pod admission.
func meshCredential(name string) bool {
	return name == callerjwt.AppJWTSecretName || name == meshinagent.CertsVolumeName ||
		strings.HasPrefix(name, constants.MeshInTLSSecretNamePrefix)
}

func (wh *Webhook) ValidateTLSReplicaMount(_ context.Context, pod *corev1.Pod, namespace string) (bool, string) {
	used, valid := validMeshCredentials(&pod.Spec)
	if !valid {
		recordTLSReplicaMountDenied(namespace, tlsReplicaDenyReasonNonD2Container)
		return false, codeTLSReplicaMountDenied
	}
	if used {
		recordTLSReplicaMountValidated(tlsReplicaAllowResultD2)
	} else {
		recordTLSReplicaMountValidated(tlsReplicaAllowResultNoReplica)
	}
	return true, ""
}

func credentialEnv(c *corev1.Container) bool {
	for _, e := range c.Env {
		if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil && meshCredential(e.ValueFrom.SecretKeyRef.Name) {
			return true
		}
	}
	for _, e := range c.EnvFrom {
		if e.SecretRef != nil && meshCredential(e.SecretRef.Name) {
			return true
		}
	}
	return false
}

// The API still accepts legacy inline volume sources with local Secret references.
func protectedStorageSecret(v *corev1.Volume) bool {
	protected := func(r *corev1.LocalObjectReference) bool { return r != nil && meshCredential(r.Name) }
	return v.CSI != nil && protected(v.CSI.NodePublishSecretRef) ||
		v.AzureFile != nil && meshCredential(v.AzureFile.SecretName) ||
		v.CephFS != nil && protected(v.CephFS.SecretRef) ||
		v.Cinder != nil && protected(v.Cinder.SecretRef) ||
		v.FlexVolume != nil && protected(v.FlexVolume.SecretRef) ||
		v.ISCSI != nil && protected(v.ISCSI.SecretRef) ||
		v.RBD != nil && protected(v.RBD.SecretRef) ||
		v.ScaleIO != nil && protected(v.ScaleIO.SecretRef) ||
		v.StorageOS != nil && protected(v.StorageOS.SecretRef)
}

// A credential may only be a direct volume belonging to the canonical agent.
// Validate the final object, including edits made after the injector ran.
func validMeshCredentials(spec *corev1.PodSpec) (used, valid bool) {
	var jwt, certs, hosts bool
	for i := range spec.Volumes {
		v := &spec.Volumes[i]
		if v.Projected != nil {
			for _, p := range v.Projected.Sources {
				if p.Secret != nil && meshCredential(p.Secret.Name) {
					return true, false
				}
			}
		}
		if protectedStorageSecret(v) {
			return true, false
		}
		if v.Name == meshinagent.HostsVolumeName && v.ConfigMap != nil {
			want := meshinagent.SharedHostsVolume()
			want.ConfigMap.DefaultMode = v.ConfigMap.DefaultMode
			hosts = reflect.DeepEqual(*v, want)
		}
		if v.Secret == nil || !meshCredential(v.Secret.SecretName) {
			continue
		}
		s := v.Secret
		if len(s.Items) != 0 || s.Optional == nil || !*s.Optional {
			return true, false
		}
		switch {
		case s.SecretName == callerjwt.AppJWTSecretName && v.Name == meshinagent.JWTSecretVolumeName:
			jwt = true
		case s.SecretName != callerjwt.AppJWTSecretName && v.Name == meshinagent.CertsVolumeName:
			certs = true
		default:
			return true, false
		}
	}
	for _, r := range spec.ImagePullSecrets {
		if meshCredential(r.Name) {
			return true, false
		}
	}
	var agent *corev1.Container
	for i := range spec.Containers {
		c := &spec.Containers[i]
		if credentialEnv(c) {
			return true, false
		}
		if c.Name == meshinagent.ContainerName {
			agent = c
		}
	}
	for i := range spec.InitContainers {
		c := &spec.InitContainers[i]
		if credentialEnv(c) || c.Name == meshinagent.ContainerName {
			return true, false
		}
	}
	for i := range spec.EphemeralContainers {
		c := (*corev1.Container)(&spec.EphemeralContainers[i].EphemeralContainerCommon)
		if credentialEnv(c) {
			return true, false
		}
		for _, m := range c.VolumeMounts {
			if m.Name == meshinagent.JWTSecretVolumeName || m.Name == meshinagent.CertsVolumeName {
				return true, false
			}
		}
	}
	if !jwt && !certs {
		return false, true
	}
	if !jwt || certs == meshinagent.HTTPOnly() || !hosts || agent == nil || spec.ShareProcessNamespace != nil && *spec.ShareProcessNamespace {
		return true, false
	}
	pod := &corev1.Pod{Spec: *spec}
	return true, (!certs || isLegitMeshInReplicaVolume(pod, meshinagent.CertsVolumeName)) &&
		isLegitMeshInReplicaVolume(pod, meshinagent.JWTSecretVolumeName) && trustedAgent(*agent)
}

// Process configuration is immutable. Render the embedded NGINX script only once.
var credentialAgent = sync.OnceValue(meshinagent.ContainerSpec)
var httpCredentialAgent = sync.OnceValue(meshinagent.ContainerSpec)

// Compare the executable and inputs, not just the container name. Account
// for API defaulting and the read-only service-account mount.
func trustedAgent(c corev1.Container) bool {
	render := credentialAgent
	if meshinagent.HTTPOnly() {
		render = httpCredentialAgent
	}
	want := render()
	if len(c.VolumeMounts) == len(want.VolumeMounts)+1 {
		m := c.VolumeMounts[len(want.VolumeMounts)]
		if !m.ReadOnly || m.MountPath != "/var/run/secrets/kubernetes.io/serviceaccount" || !strings.HasPrefix(m.Name, "kube-api-access-") {
			return false
		}
		c.VolumeMounts = c.VolumeMounts[:len(want.VolumeMounts)]
	}
	if c.TerminationMessagePath != "" && c.TerminationMessagePath != "/dev/termination-log" {
		return false
	}
	return c.Image == want.Image && reflect.DeepEqual(c.Command, want.Command) && len(c.Args) == 0 &&
		c.WorkingDir == "" && reflect.DeepEqual(c.Env, want.Env) && len(c.EnvFrom) == 0 &&
		reflect.DeepEqual(c.VolumeMounts, want.VolumeMounts) && len(c.VolumeDevices) == 0 &&
		reflect.DeepEqual(c.SecurityContext, want.SecurityContext) && c.Lifecycle == nil &&
		c.LivenessProbe == nil && c.StartupProbe == nil && c.ReadinessProbe == nil
}

func isLegitMeshInReplicaVolume(pod *corev1.Pod, volumeName string) bool {
	if volumeName != constants.MeshInCertsVolumeName && volumeName != meshinagent.JWTSecretVolumeName {
		return false
	}
	mounted := false
	for _, list := range [][]corev1.Container{pod.Spec.InitContainers, pod.Spec.Containers} {
		for i := range list {
			c := &list[i]
			for _, vm := range c.VolumeMounts {
				if vm.Name != volumeName {
					continue
				}
				if c.Name != constants.MeshInAgentContainerName {
					return false
				}
				mounted = true
			}
		}
	}
	return mounted
}
