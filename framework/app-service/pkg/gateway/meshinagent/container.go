package meshinagent

import (
	"encoding/base64"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	meshInAgentImageEnv = "MESH_IN_AGENT_IMAGE"
	// DefaultImage is the mesh-in-agent product image (engine: nginx+njs+stream) (digest pin in charts; no :latest).
	DefaultImage        = "beclab/mesh-in-agent:1.30.0-r5"
	listenPortName      = "mesh-in-http"
	httpsListenPortName = "mesh-in-https"

	CertsVolumeName   = constants.MeshInCertsVolumeName
	CertsMountPath    = "/var/run/olares/mesh-in-certs"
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

// Managed Entry terminates user TLS at L4. Only shared API calls need a
// local HTTP proxy. Older releases without Entry still serve HTTPS at AGW.
func HTTPOnly() bool { _, managed := os.LookupEnv("TRAFFIC_ENTRY_UID"); return managed }

// ContainerSpec returns the mesh-in agent sidecar (JWT inject + TLS offload).
func ContainerSpec() corev1.Container {
	uid := constants.MeshInAgentUID
	nonRoot := true
	noEsc := false
	c := corev1.Container{
		Name:            ContainerName,
		Image:           meshInAgentImage(),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"/bin/sh", "-c", agentStartScript()},
		Ports: []corev1.ContainerPort{
			{
				Name:          listenPortName,
				ContainerPort: HTTPListenPort,
				Protocol:      corev1.ProtocolTCP,
			},
			{
				Name:          httpsListenPortName,
				ContainerPort: HTTPSListenPort,
				Protocol:      corev1.ProtocolTCP,
			},
		},
		Env: []corev1.EnvVar{
			{Name: FailClosedEnv, Value: "true"},
			{Name: "MESH_IN_AGENT_LISTEN_PORT", Value: fmt.Sprintf("%d", HTTPListenPort)},
			{Name: "MESH_IN_AGENT_HTTPS_LISTEN_PORT", Value: fmt.Sprintf("%d", HTTPSListenPort)},
			{Name: "MESH_IN_AGENT_GATEWAY_HOST", Value: DefaultGatewayHost},
			{Name: "MESH_IN_AGENT_GATEWAY_HTTP_PORT", Value: "80"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: JWTSecretVolumeName, MountPath: JWTSecretMountPath, ReadOnly: true},
			{Name: CertsVolumeName, MountPath: CertsMountPath, ReadOnly: true},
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
	if HTTPOnly() {
		c.Ports = c.Ports[:1]
		c.Env = slices.DeleteFunc(c.Env, func(e corev1.EnvVar) bool { return e.Name == "MESH_IN_AGENT_HTTPS_LISTEN_PORT" })
		c.VolumeMounts = slices.DeleteFunc(c.VolumeMounts, func(m corev1.VolumeMount) bool { return m.Name == CertsVolumeName })
	}
	return c
}

func agentStartScript() string {
	if HTTPOnly() {
		encode := base64.StdEncoding.EncodeToString
		conf := RenderNginxConf(NginxConfInput{FailClosed: true})
		return SharedHostsHeader + fmt.Sprintf(`set -eu
mkdir -p /tmp/mesh-in /var/log/nginx
echo '%s' | base64 -d > /tmp/mesh-in/bearer.js
echo '%s' | base64 -d > /tmp/mesh-in/nginx.conf
exec nginx -c /tmp/mesh-in/nginx.conf -g 'daemon off;'
`, encode([]byte(httpBearerJS())), encode([]byte(conf)))
	}
	// Generate a pod-local placeholder only when real TLS
	// material is absent at startup; njs hot-switches new connections to real
	// files when they appear.
	confHTTPS := RenderNginxConf(NginxConfInput{FailClosed: true, EnableHTTPS: true})
	js := BearerJS()
	httpsB64 := base64.StdEncoding.EncodeToString([]byte(confHTTPS))
	jsB64 := base64.StdEncoding.EncodeToString([]byte(js))
	return fmt.Sprintf(`set -eu
mkdir -p /tmp/mesh-in /var/log/nginx %s
echo '%s' | base64 -d > /tmp/mesh-in/bearer.js
echo '%s' | base64 -d > /tmp/mesh-in/nginx.conf
CERT_DIR="%s"
if [ -s "$CERT_DIR/tls.crt" ] && [ -s "$CERT_DIR/tls.key" ]; then
  echo "mesh-in-agent: HTTPS listeners up; TLS mode=real (certs present under $CERT_DIR)"
else
  if command -v ensure-placeholder-cert >/dev/null 2>&1; then
    ensure-placeholder-cert -dir %s
  else
    echo "mesh-in-agent: ensure-placeholder-cert missing; HTTPS cannot start without real certs" >&2
    exit 1
  fi
  echo "mesh-in-agent: HTTPS listeners up; TLS mode=placeholder"
fi
exec nginx -c /tmp/mesh-in/nginx.conf -g 'daemon off;'
`, PlaceholderCertDir, jsB64, httpsB64, CertsMountPath, PlaceholderCertDir)
}

// InitContainerSpec installs OUTPUT REDIRECT rules for Shared gateway HTTP/HTTPS.
// Every REDIRECT must pin -d to the gateway data-plane IP (same constraint for
// 80 and 443): mesh-in always forwards to the gateway and cannot recover the
// original destination under REDIRECT when SNI is absent.
//
// Exclusions on REDIRECT owners: mesh-in 1651 (no self-loop), linkerd 2102,
// envoy 1555 (legacy oes coexistence).
//
// Resolve failure must not block the workload (exit 0 after retries).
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
	var httpsRule, listenerGuard string
	if HTTPOnly() {
		// Nested guests reach the primary address of their bridge, not
		// loopback. Drop direct ingress before NAT, preserving redirected
		// guest connections whose original destination was the gateway.
		listenerGuard = `iptables -t mangle -C PREROUTING ! -i lo -p tcp --dport "$HTTP_PORT" -j DROP 2>/dev/null \
  || iptables -t mangle -I PREROUTING 1 ! -i lo -p tcp --dport "$HTTP_PORT" -j DROP || exit 1
`
	} else {
		httpsRule = fmt.Sprintf(`  iptables -t nat -C OUTPUT -p tcp -d "$ip" --dport 443 $OWNER_SKIP -j REDIRECT --to-ports "%d" 2>/dev/null \
    || iptables -t nat -I OUTPUT 1 -p tcp -d "$ip" --dport 443 $OWNER_SKIP -j REDIRECT --to-ports "%d"
`, HTTPSListenPort, HTTPSListenPort)
	}
	return fmt.Sprintf(`set -u
GW_HOST="${MESH_IN_AGENT_GATEWAY_HOST:-%s}"
NGINX_UID="%s"
ENVOY_UID="%s"
LINKERD_UID="%s"
HTTP_PORT="%d"
GW_IPS=""
%s
normalize_ips() {
  echo "$1" | tr ',;' '  ' | tr -s '[:space:]' '\n' | awk 'NF && !seen[$0]++' | tr '\n' ' '
}

if [ -n "${MESH_IN_AGENT_GATEWAY_IPS:-}" ]; then
  GW_IPS=$(normalize_ips "$MESH_IN_AGENT_GATEWAY_IPS")
  echo "mesh-in-agent: using gateway IPs from env: $GW_IPS"
fi

if [ -z "$GW_IPS" ]; then
  attempt=1
  while [ "$attempt" -le 3 ]; do
    resolved=""
    for h in "$GW_HOST" "app-gateway-data.os-gateway.svc.cluster.local"; do
      ip=""
      if command -v getent >/dev/null 2>&1; then
        ip=$(getent ahosts "$h" 2>/dev/null | awk '{print $1; exit}')
      fi
      if [ -z "$ip" ] && command -v nslookup >/dev/null 2>&1; then
        ip=$(nslookup "$h" 2>/dev/null | awk '/^Address: / { a=$2 } END { print a }')
      fi
      if [ -n "$ip" ]; then
        echo "mesh-in-agent: resolved $h -> $ip"
        resolved="$resolved $ip"
      fi
    done
    GW_IPS=$(normalize_ips "$resolved")
    if [ -n "$GW_IPS" ]; then
      break
    fi
    echo "mesh-in-agent: gateway resolve attempt $attempt/3 failed" >&2
    attempt=$((attempt + 1))
    if [ "$attempt" -le 3 ]; then
      sleep 1
    fi
  done
fi

if [ -z "$GW_IPS" ]; then
  echo "mesh-in-agent: cannot resolve gateway host $GW_HOST; continuing without redirects (workload not blocked)" >&2
  exit 0
fi

OWNER_SKIP="-m owner ! --uid-owner $NGINX_UID -m owner ! --uid-owner $ENVOY_UID -m owner ! --uid-owner $LINKERD_UID"
echo "mesh-in-agent: redirect ips=[$GW_IPS] :80->$HTTP_PORT (skip uid $NGINX_UID/$ENVOY_UID/$LINKERD_UID)"
for ip in $GW_IPS; do
  iptables -t nat -C OUTPUT -p tcp -d "$ip" --dport 80 $OWNER_SKIP -j REDIRECT --to-ports "$HTTP_PORT" 2>/dev/null \
    || iptables -t nat -I OUTPUT 1 -p tcp -d "$ip" --dport 80 $OWNER_SKIP -j REDIRECT --to-ports "$HTTP_PORT"
%sdone
echo "mesh-in-agent: installed OUTPUT redirects:"
iptables -t nat -S OUTPUT 2>/dev/null || true
`, DefaultGatewayHost, NginxWorkerUID(), envoyUID, linkerdUID, HTTPListenPort, listenerGuard, httpsRule)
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

// CertsVolume mounts caller TLS material (optional until replica Ready).
// When viewer is non-empty, secretName is olares-mesh-in-tls-<viewer>.
func CertsVolume() corev1.Volume {
	return CertsVolumeForViewer("")
}

// CertsVolumeForViewer mounts olares-mesh-in-tls-<viewer> (or the legacy
// olares-mesh-in-certs name when viewer is empty).
func CertsVolumeForViewer(viewer string) corev1.Volume {
	secretName := "olares-mesh-in-certs"
	viewer = strings.ToLower(strings.TrimSpace(viewer))
	if viewer != "" {
		secretName = constants.MeshInTLSSecretNamePrefix + viewer
	}
	return corev1.Volume{
		Name: CertsVolumeName,
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: secretName,
				Optional:   boolPtr(true),
			},
		},
	}
}

// SharedHostsVolume mounts auth-hosts and tls-hosts allowlists from ConfigMap.
func SharedHostsVolume() corev1.Volume {
	v := corev1.Volume{
		Name: HostsVolumeName,
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: "olares-mesh-in-shared-hosts"},
				Optional:             boolPtr(true),
				Items: []corev1.KeyToPath{
					{Key: SharedHostsFileName, Path: SharedHostsFileName},
					{Key: TLSHostsFileName, Path: TLSHostsFileName},
				},
			},
		},
	}
	if HTTPOnly() {
		v.ConfigMap.Items = v.ConfigMap.Items[:1]
	}
	return v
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
