package meshinagent

import (
	"strings"
	"testing"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
)

func TestCallerHTTPOnly(t *testing.T) {
	conf := RenderNginxConf(NginxConfInput{})
	for _, want := range []string{"listen 16080;", callerjwt.CallerJWTHeaderName + " $mesh_in_caller_jwt", "main.authDeny", "return 401", "proxy_set_header Upgrade $http_upgrade", "proxy_set_header Connection $connection_upgrade", "proxy_http_version 1.1", "proxy_pass http://mesh_in_gateway", "client_max_body_size " + constants.MeshInMaxBodySize + ";", "proxy_buffering off", "proxy_request_buffering off", "keepalive 16;", "proxy_read_timeout " + constants.MeshInProxyReadTimeout, "proxy_send_timeout " + constants.MeshInProxySendTimeout} {
		if !strings.Contains(conf, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, removed := range []string{"ssl_", "stream {", "16443", "16444", "placeholder", "tls.key", "decideOffload"} {
		if strings.Contains(conf+BearerJS()+agentStartScript()+IptablesInitScript(), removed) {
			t.Errorf("retained %q", removed)
		}
	}
}

func TestMeshInMaxBodySizeIsAPIUploadBound(t *testing.T) {
	// Keep above nginx's 1m default and below multi-GB fileserver caps; 100m
	// is the hop-local ceiling for Shared east-west relays.
	if constants.MeshInMaxBodySize != "100m" {
		t.Fatalf("MeshInMaxBodySize = %q, want \"100m\"", constants.MeshInMaxBodySize)
	}
}

func TestContainerSpecNonStub(t *testing.T) {
	c := ContainerSpec()
	if IsStubImage(c.Image) {
		t.Fatalf("default image must not be stub: %s", c.Image)
	}
	if c.Image != DefaultImage {
		t.Fatalf("image = %q, want %q", c.Image, DefaultImage)
	}
	if len(c.Ports) != 1 || c.Ports[0].ContainerPort != HTTPListenPort {
		t.Fatal("unexpected caller listeners")
	}
	for _, m := range c.VolumeMounts {
		if m.Name == constants.MeshInCertsVolumeName {
			t.Fatal("private key mounted")
		}
	}
	if c.SecurityContext == nil || c.SecurityContext.RunAsUser == nil || *c.SecurityContext.RunAsUser != 1651 {
		t.Fatalf("runAsUser = %#v, want 1651", c.SecurityContext)
	}
	foundFailClosed := false
	for _, env := range c.Env {
		if env.Name == FailClosedEnv && env.Value == "true" {
			foundFailClosed = true
		}
	}
	if !foundFailClosed {
		t.Fatalf("missing %s=true", FailClosedEnv)
	}
	cmd := strings.Join(c.Command, " ")
	if !strings.Contains(cmd, "base64 -d") || !strings.Contains(cmd, "nginx -c") {
		t.Fatalf("start command must materialize conf then exec nginx: %#v", c.Command)
	}
	if strings.Contains(cmd, "sni_map.conf") {
		t.Fatal("start script must not build static sni_map")
	}
}
func TestInitContainerSpec(t *testing.T) {
	c := InitContainerSpec()
	if c.Name != InitContainerName {
		t.Fatalf("name = %q", c.Name)
	}
	if c.SecurityContext == nil || c.SecurityContext.Capabilities == nil {
		t.Fatal("expected NET_ADMIN capabilities")
	}
	if c.SecurityContext == nil || c.SecurityContext.RunAsUser == nil || *c.SecurityContext.RunAsUser != 0 {
		t.Fatal("iptables init must run as root")
	}
	script := strings.Join(c.Command, " ")
	for _, want := range []string{
		"iptables", "-I OUTPUT", "--dport 80", "REDIRECT", "16080", "os-gateway",
		`-d "$ip"`,
		`NGINX_UID="1651"`,
		`LINKERD_UID="2102"`,
		`ENVOY_UID="1555"`,
		"! --uid-owner $NGINX_UID",
		"! --uid-owner $LINKERD_UID",
		"exit 1",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("init script missing %q in %#v", want, c.Command)
		}
	}
	if strings.Contains(script, `--uid-owner "$NGINX_UID" -j RETURN`) ||
		strings.Contains(script, `--uid-owner $NGINX_UID -j RETURN`) {
		t.Fatal("must not install blanket uid RETURN (blocks Linkerd mTLS)")
	}
	if strings.Contains(script, "*:443") {
		t.Fatal("must not advertise blanket *:443 redirect")
	}
}

func TestJWTSecretVolumeUsesCallerJWT(t *testing.T) {
	v := JWTSecretVolume()
	if v.Secret == nil {
		t.Fatal("expected secret volume")
	}
	if v.Secret.SecretName != callerjwt.AppJWTSecretName {
		t.Fatalf("secretName = %q, want %q", v.Secret.SecretName, callerjwt.AppJWTSecretName)
	}
	if v.Secret.Optional == nil || !*v.Secret.Optional {
		t.Fatal("caller-jwt mount must be optional (Pod start); fail-closed via njs authDeny")
	}
}

func TestSharedHostsVolumeOnlyHTTP(t *testing.T) {
	v := SharedHostsVolume()
	if v.ConfigMap == nil || len(v.ConfigMap.Items) != 1 || v.ConfigMap.Items[0].Key != SharedHostsFileName {
		t.Fatal("expected only HTTP host projection")
	}
}
