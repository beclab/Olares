package meshinagent

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	meshInAgentImageEnv = "MESH_IN_AGENT_IMAGE"
	// DefaultImage matches the admission and offline installation defaults.
	DefaultImage      = "beclab/mesh-in-agent:1.30.9-r1-check-3ded6a558"
	listenPortName    = "mesh-in-http"
	HostsVolumeName   = constants.MeshInSharedHostsCMName
	HostsMountPath    = "/var/run/olares/mesh-in-shared-hosts"
	ConfVolumeName    = "olares-mesh-in-agent-conf"
	ConfMountPath     = "/etc/nginx"
	InitContainerName = "olares-mesh-in-agent-iptables"
)

// NginxWorkerUID is the mesh-in process uid (constants.MeshInAgentUID).
func NginxWorkerUID() string {
	return strconv.FormatInt(constants.MeshInAgentUID, 10)
}

// ContainerSpec returns the mesh-in agent sidecar (HTTP JWT injection).
func ContainerSpec() corev1.Container {
	uid := constants.MeshInAgentUID
	nonRoot := true
	noEsc := false
	always := corev1.ContainerRestartPolicyAlways
	return corev1.Container{
		Name:            ContainerName,
		RestartPolicy:   &always,
		StartupProbe:    &corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromString(listenPortName)}}, PeriodSeconds: 1, FailureThreshold: 30},
		Image:           meshInAgentImage(),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"/bin/sh", "-c", agentStartScript()},
		Ports: []corev1.ContainerPort{
			{
				Name:          listenPortName,
				ContainerPort: HTTPListenPort,
				Protocol:      corev1.ProtocolTCP,
			},
		},
		Env: []corev1.EnvVar{
			{Name: FailClosedEnv, Value: "true"},
			{Name: "MESH_IN_AGENT_LISTEN_PORT", Value: fmt.Sprintf("%d", HTTPListenPort)},
			{Name: "MESH_IN_AGENT_GATEWAY_HOST", Value: DefaultGatewayHost},
			{Name: "MESH_IN_AGENT_GATEWAY_HTTP_PORT", Value: "80"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: JWTSecretVolumeName, MountPath: JWTSecretMountPath, ReadOnly: true},
			{Name: HostsVolumeName, MountPath: HostsMountPath, ReadOnly: true},
		},
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:                &uid,
			RunAsGroup:               &uid,
			RunAsNonRoot:             &nonRoot,
			AllowPrivilegeEscalation: &noEsc,
		},
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("10m"),
				corev1.ResourceMemory: resource.MustParse("32Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("64Mi"),
			},
		},
	}
}

func agentStartScript() string {
	encode := base64.StdEncoding.EncodeToString
	conf := RenderNginxConf(NginxConfInput{})
	return SharedHostsHeader + fmt.Sprintf(`set -eu
mkdir -p /tmp/mesh-in /var/log/nginx
echo '%s' | base64 -d > /tmp/mesh-in/bearer.js
echo '%s' | base64 -d > /tmp/mesh-in/nginx.conf
exec nginx -c /tmp/mesh-in/nginx.conf -g 'daemon off;'
`, encode([]byte(BearerJS())), encode([]byte(conf)))
}

// InitContainerSpec redirects HTTP only to the shared gateway.
func InitContainerSpec() corev1.Container {
	return InitContainerSpecWithGatewayIPs("")
}

// InitContainerSpecWithGatewayIPs is InitContainerSpec with an optional
// comma/space-separated ClusterIP list (admission snapshot). Empty falls back
// to DNS inside the init script.
func InitContainerSpecWithGatewayIPs(gatewayIPs string) corev1.Container {
	root := int64(0)
	env := []corev1.EnvVar{
		{Name: "MESH_IN_AGENT_GATEWAY_HOST", Value: DefaultGatewayHost},
	}
	if ips := strings.TrimSpace(gatewayIPs); ips != "" {
		env = append(env, corev1.EnvVar{Name: GatewayIPsEnv, Value: ips})
	}

	return corev1.Container{
		Name:            InitContainerName,
		Image:           meshInAgentImage(),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"/bin/sh", "-c", IptablesInitScript()},
		Env:             env,
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:    &root,
			Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"NET_ADMIN", "NET_RAW"}},
		},
	}
}

// IptablesInitScript renders the mesh-in iptables bootstrap shell (unit-tested).
func IptablesInitScript() string {
	envoyUID := strconv.FormatInt(constants.EnvoyUID, 10)
	linkerdUID := strconv.FormatInt(constants.LinkerdProxyUID, 10)
	return fmt.Sprintf(`set -eu
GW_HOST="${MESH_IN_AGENT_GATEWAY_HOST:-%s}"
NGINX_UID="%s"
ENVOY_UID="%s"
LINKERD_UID="%s"
HTTP_PORT="%d"

# Only exact IPv4 destinations can be used with the IPv4 REDIRECT rule.
gateway_ips() {
  tr ',;' '  ' | tr -s '[:space:]' '\n' | awk -F '[.]' '
    NF == 4 && $0 != "0.0.0.0" {
      for (i = 1; i <= 4; i++)
        if ($i !~ /^[0-9]+$/ || $i ~ /^0[0-9]/ || length($i) > 3 || $i > 255) next
      if (!seen[$0]++) print
    }'
}

resolve_gateway() {
  if command -v getent >/dev/null 2>&1; then
    ips=$(getent ahosts "$1" 2>/dev/null | awk '{print $1}' | gateway_ips)
    if [ -n "$ips" ]; then
      echo "$ips"
      return
    fi
  fi
  # BusyBox also prints the resolver address before the first answer.
  nslookup -type=A "$1" 2>/dev/null | awk '
    /^Name:/ { answer=1 }
    answer && $1=="Address:" { print $2 }' | gateway_ips
}

GW_IPS=$(echo "${MESH_IN_AGENT_GATEWAY_IPS:-}" | gateway_ips)
if [ -n "$GW_IPS" ]; then
  echo "mesh-in-agent: using gateway IPs from env: $GW_IPS"
else
  attempt=1
  while [ "$attempt" -le 3 ]; do
    for h in "$GW_HOST" "app-gateway-data.os-gateway.svc.cluster.local"; do
      GW_IPS=$(resolve_gateway "$h")
      if [ -n "$GW_IPS" ]; then
        echo "mesh-in-agent: resolved $h -> $GW_IPS"
        break 2
      fi
    done
    echo "mesh-in-agent: gateway resolve attempt $attempt/3 failed" >&2
    attempt=$((attempt + 1))
    if [ "$attempt" -le 3 ]; then
      sleep 1
    fi
  done
fi

# A completed init container cannot repair missing rules when DNS recovers.
if [ -z "$GW_IPS" ]; then
  echo "mesh-in-agent: no IPv4 address for $GW_HOST; redirect initialization failed" >&2
  exit 1
fi

OWNER_SKIP="-m owner ! --uid-owner $NGINX_UID -m owner ! --uid-owner $ENVOY_UID -m owner ! --uid-owner $LINKERD_UID"
echo "mesh-in-agent: redirect ips=[$GW_IPS] :80->$HTTP_PORT (skip uid $NGINX_UID/$ENVOY_UID/$LINKERD_UID)"
for ip in $GW_IPS; do
  iptables -t nat -C OUTPUT -p tcp -d "$ip" --dport 80 $OWNER_SKIP -j REDIRECT --to-ports "$HTTP_PORT" 2>/dev/null \
    || iptables -t nat -I OUTPUT 1 -p tcp -d "$ip" --dport 80 $OWNER_SKIP -j REDIRECT --to-ports "$HTTP_PORT"
done
echo "mesh-in-agent: installed OUTPUT redirects:"
iptables -t nat -S OUTPUT 2>/dev/null || true
`, DefaultGatewayHost, NginxWorkerUID(), envoyUID, linkerdUID, HTTPListenPort)
}

// JWTSecretVolume mounts the caller JWT-SVID Secret issued by callerjwt (name must match AppJWTSecretName).
// Optional is true so a missing Secret does not block Pod startup; fail-closed for
// allowlisted hosts is enforced by njs authDeny (401) when the token file is absent.
func JWTSecretVolume() corev1.Volume {
	return corev1.Volume{
		Name: JWTSecretVolumeName,
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: callerjwt.AppJWTSecretName,
				Optional:   boolPtr(true),
			},
		},
	}
}

// SharedHostsVolume projects only the HTTP authorization list.
func SharedHostsVolume() corev1.Volume {
	return corev1.Volume{
		Name: HostsVolumeName,
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: "olares-mesh-in-shared-hosts"},
				Optional:             boolPtr(true),
				Items: []corev1.KeyToPath{
					{Key: SharedHostsFileName, Path: SharedHostsFileName},
				},
			},
		},
	}
}

// ConfVolume is reserved for a follow-up that seeds RenderNginxConf (or copies
// image defaults) into an emptyDir before mounting at ConfMountPath. Callers
// must not mount it empty over /etc/nginx.
func ConfVolume() corev1.Volume {
	return corev1.Volume{
		Name: ConfVolumeName,
		VolumeSource: corev1.VolumeSource{
			EmptyDir: &corev1.EmptyDirVolumeSource{},
		},
	}
}

// ConfSeedInitContainerSpec copies the product image /etc/nginx into ConfVolume
// so a later mount at ConfMountPath does not start empty. Prefer this (or
// writing RenderNginxConf) before remounting ConfVolume on the sidecar.
func ConfSeedInitContainerSpec() corev1.Container {
	return corev1.Container{
		Name:            "olares-mesh-in-agent-conf-seed",
		Image:           meshInAgentImage(),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command: []string{
			"/bin/sh", "-c",
			"cp -a /etc/nginx/. /conf/ && chmod -R a+rX /conf",
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: ConfVolumeName, MountPath: "/conf"},
		},
	}
}

func meshInAgentImage() string {
	if img := strings.TrimSpace(os.Getenv(meshInAgentImageEnv)); img != "" {
		return img
	}
	return DefaultImage
}

func boolPtr(v bool) *bool { return &v }

// IsStubImage reports whether image is the deprecated scaffold stub.
func IsStubImage(image string) bool {
	return strings.Contains(image, "0.0.0-stub")
}
