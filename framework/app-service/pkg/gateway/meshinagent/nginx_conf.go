package meshinagent

import (
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
)

const (
	// HTTPListenPort receives redirected outbound TCP/80 toward the shared gateway.
	HTTPListenPort = 16080
	// HTTPSListenPort receives redirected outbound TCP/443 (SNI preread).
	HTTPSListenPort = 16443
	// HTTPSTerminatePort is the loopback HTTPS server after SNI allowlist match.
	HTTPSTerminatePort = 16444

	// SharedHostsFileName is the auth-hosts ConfigMap key / projected file.
	SharedHostsFileName = "shared-hosts.txt"
	// TLSHostsFileName is the TLS-offload allowlist ConfigMap key / projected file.
	TLSHostsFileName = "tls-hosts.txt"

	placeholderJSONBody = `{"error":"mesh_in_tls_placeholder","message":"Platform TLS replica not ready; using pod-local placeholder certificate. Retry or use http:// for in-cluster Shared access.","tlsMode":"placeholder","retryAfterSeconds":5}`
)

// NginxConfInput feeds RenderNginxConf.
type NginxConfInput struct {
	HTTPListenPort     int
	HTTPSListenPort    int
	HTTPSTerminatePort int
	GatewayHost        string
	GatewayHTTPPort    int
	JWTTokenPath       string
	CertDir            string
	PlaceholderCertDir string
	HostsFile          string
	TLSHostsFile       string
	PlatformDomain     string
	FailClosed         bool
	// EnableHTTPS includes stream + ssl terminate. When false, HTTP JWT only.
	EnableHTTPS bool
}

// RenderNginxConf builds nginx+njs config for:
//   - HTTP :16080 JWT inject → gateway:80
//   - when EnableHTTPS: stream :16443 ssl_preread + decideOffload
//     (allowlist → :16444 terminate+JWT; else SNI:443 passthrough)
func RenderNginxConf(in NginxConfInput) string {
	if in.HTTPListenPort <= 0 {
		in.HTTPListenPort = HTTPListenPort
	}
	if in.HTTPSListenPort <= 0 {
		in.HTTPSListenPort = HTTPSListenPort
	}
	if in.HTTPSTerminatePort <= 0 {
		in.HTTPSTerminatePort = HTTPSTerminatePort
	}
	if in.GatewayHost == "" {
		in.GatewayHost = DefaultGatewayHost
	}
	if in.GatewayHTTPPort <= 0 {
		in.GatewayHTTPPort = 80
	}
	if in.JWTTokenPath == "" {
		in.JWTTokenPath = JWTSecretMountPath + "/token"
	}
	if in.CertDir == "" {
		in.CertDir = CertsMountPath
	}
	if in.PlaceholderCertDir == "" {
		in.PlaceholderCertDir = PlaceholderCertDir
	}
	if in.HostsFile == "" {
		in.HostsFile = HostsMountPath + "/" + SharedHostsFileName
	}
	if in.TLSHostsFile == "" {
		in.TLSHostsFile = HostsMountPath + "/" + TLSHostsFileName
	}
	if in.PlatformDomain == "" {
		in.PlatformDomain = "olares.com"
	}

	failClosedNote := "# fail-closed: allowlisted host + empty jwt returns 401"
	if !in.FailClosed {
		failClosedNote = "# fail-open (dev only): empty jwt still proxied"
	}

	locationBody := func(https bool) string {
		var lb strings.Builder
		if in.EnableHTTPS {
			lb.WriteString("      js_set $mesh_in_host_ok main.checkHost;\n")
		}
		lb.WriteString("      js_set $mesh_in_caller_jwt main.callerJwt;\n")
		if https {
			lb.WriteString("      js_set $mesh_in_tls_mode main.tlsMode;\n")
			lb.WriteString("      if ($mesh_in_host_ok = \"0\") { return 421; }\n")
			lb.WriteString("      if ($mesh_in_tls_mode = \"placeholder\") { return 503; }\n")
		}
		if in.FailClosed {
			lb.WriteString("      js_set $mesh_in_auth_deny main.authDeny;\n")
			lb.WriteString("      if ($mesh_in_auth_deny = \"1\") { return 401; }\n")
		}
		lb.WriteString("      proxy_http_version 1.1;\n")
		lb.WriteString("      proxy_buffering off;\n")
		// Stream the request body instead of spooling it to disk first: the
		// sidecar runs under a 64Mi memory limit and buffering a large upload
		// adds a full write-then-read round trip before the gateway sees it.
		lb.WriteString("      proxy_request_buffering off;\n")
		lb.WriteString(fmt.Sprintf("      proxy_read_timeout %s;\n", constants.MeshInProxyReadTimeout))
		lb.WriteString(fmt.Sprintf("      proxy_send_timeout %s;\n", constants.MeshInProxySendTimeout))
		lb.WriteString("      proxy_set_header Host $host;\n")
		lb.WriteString("      proxy_set_header X-Forwarded-Proto $scheme;\n")
		lb.WriteString("      proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n")
		// Connection/Upgrade are hop-by-hop: nginx drops them unless a location
		// forwards them explicitly, which silently downgrades every WebSocket
		// handshake routed through this hop (e.g. cross-instance Shared audio
		// streams) into a plain request the callee answers with a non-101 status.
		lb.WriteString("      proxy_set_header Upgrade $http_upgrade;\n")
		lb.WriteString("      proxy_set_header Connection $connection_upgrade;\n")
		lb.WriteString(fmt.Sprintf("      proxy_set_header %s $mesh_in_caller_jwt;\n", callerjwt.CallerJWTHeaderName))
		lb.WriteString("      proxy_pass_request_headers on;\n")
		lb.WriteString(fmt.Sprintf("      proxy_pass http://%s:%d;\n", in.GatewayHost, in.GatewayHTTPPort))
		return lb.String()
	}

	var b strings.Builder
	b.WriteString("load_module /usr/lib/nginx/modules/ngx_http_js_module.so;\n")
	if in.EnableHTTPS {
		b.WriteString("load_module /usr/lib/nginx/modules/ngx_stream_js_module.so;\n")
	}
	b.WriteString("worker_processes 1;\n")
	b.WriteString("error_log /var/log/nginx/error.log warn;\n")
	b.WriteString("pid /tmp/nginx-mesh-in.pid;\n")
	b.WriteString("events { worker_connections 1024; }\n")
	b.WriteString(failClosedNote + "\n")
	b.WriteString("http {\n")
	b.WriteString("  access_log off;\n")
	// nginx -c replaces the image's main config, so nothing seeds a body limit
	// and the built-in 1m default would reject every upload above it with 413.
	// Set MeshInMaxBodySize once at http level so both the plain and TLS-offload
	// servers, and any location added later, inherit it.
	b.WriteString(fmt.Sprintf("  client_max_body_size %s;\n", constants.MeshInMaxBodySize))
	b.WriteString("  js_import main from /tmp/mesh-in/bearer.js;\n")
	b.WriteString(fmt.Sprintf("  # jwt path: %s\n", in.JWTTokenPath))
	if in.EnableHTTPS {
		b.WriteString(fmt.Sprintf("  # certs: %s\n", in.CertDir))
		b.WriteString(fmt.Sprintf("  # placeholder: %s\n", in.PlaceholderCertDir))
		b.WriteString(fmt.Sprintf("  # auth-hosts: %s\n", in.HostsFile))
		b.WriteString(fmt.Sprintf("  # tls-hosts: %s\n", in.TLSHostsFile))
		b.WriteString("  js_set $tls_cert_path main.pickCert;\n")
		b.WriteString("  js_set $tls_key_path main.pickKey;\n")
	}
	// Echoing $http_upgrade back as Connection is not enough: a plain request
	// would then carry "Connection: upgrade" too, so map it -- "upgrade" only
	// when the client actually asked for a handshake, "close" otherwise.
	b.WriteString("  map $http_upgrade $connection_upgrade {\n")
	b.WriteString("    default upgrade;\n")
	b.WriteString("    ''      close;\n")
	b.WriteString("  }\n")
	b.WriteString("  server {\n")
	b.WriteString(fmt.Sprintf("    listen %d;\n", in.HTTPListenPort))
	b.WriteString("    server_name _;\n")
	b.WriteString("    location / {\n")
	b.WriteString(locationBody(false))
	b.WriteString("    }\n")
	b.WriteString("  }\n")
	if in.EnableHTTPS {
		b.WriteString("  server {\n")
		b.WriteString(fmt.Sprintf("    listen %d ssl;\n", in.HTTPSTerminatePort))
		b.WriteString("    server_name _;\n")
		b.WriteString("    ssl_certificate $tls_cert_path;\n")
		b.WriteString("    ssl_certificate_key $tls_key_path;\n")
		b.WriteString(fmt.Sprintf("    ssl_certificate_cache max=%d inactive=%s valid=%s;\n",
			constants.MeshInCertCacheMax, constants.MeshInCertCacheInactive, constants.MeshInCertCacheValid))
		b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n")
		b.WriteString("    error_page 503 = @mesh_in_placeholder;\n")
		b.WriteString("    location / {\n")
		b.WriteString(locationBody(true))
		b.WriteString("    }\n")
		b.WriteString("    location @mesh_in_placeholder {\n")
		b.WriteString("      default_type application/json;\n")
		b.WriteString("      add_header X-Olares-Mesh-In-TLS placeholder always;\n")
		b.WriteString("      add_header X-Olares-Mesh-In-TLS-Reason waiting-replica always;\n")
		b.WriteString("      add_header Retry-After 5 always;\n")
		b.WriteString(fmt.Sprintf("      return 503 '%s';\n", placeholderJSONBody))
		b.WriteString("    }\n")
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	if in.EnableHTTPS {
		b.WriteString("stream {\n")
		b.WriteString("  js_import stream_main from /tmp/mesh-in/bearer.js;\n")
		b.WriteString("  js_set $mesh_in_upstream stream_main.decideOffload;\n")
		// Olares / modern k8s name CoreDNS as Service "coredns" (not legacy "kube-dns").
		b.WriteString("  resolver coredns.kube-system.svc.cluster.local ipv6=off valid=30s;\n")
		b.WriteString("  server {\n")
		b.WriteString(fmt.Sprintf("    listen %d;\n", in.HTTPSListenPort))
		b.WriteString("    ssl_preread on;\n")
		b.WriteString("    proxy_pass $mesh_in_upstream;\n")
		b.WriteString("    proxy_connect_timeout 5s;\n")
		b.WriteString("    proxy_timeout 3600s;\n")
		b.WriteString("  }\n")
		b.WriteString("}\n")
	}
	return b.String()
}
