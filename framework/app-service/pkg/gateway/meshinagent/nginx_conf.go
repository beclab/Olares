package meshinagent

import (
	"fmt"
	"strings"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/callerjwt"
)

const (
	// HTTPListenPort receives redirected outbound TCP/80 toward the shared gateway.
	HTTPListenPort      = 16080
	SharedHostsFileName = "shared-hosts.txt"
)

type NginxConfInput struct {
	HTTPListenPort  int
	GatewayHost     string
	GatewayHTTPPort int
}

func RenderNginxConf(in NginxConfInput) string {
	if in.HTTPListenPort <= 0 {
		in.HTTPListenPort = HTTPListenPort
	}
	if in.GatewayHost == "" {
		in.GatewayHost = DefaultGatewayHost
	}
	if in.GatewayHTTPPort <= 0 {
		in.GatewayHTTPPort = 80
	}
	var lb strings.Builder
	lb.WriteString("      js_set $mesh_in_caller_jwt main.callerJwt;\n")
	lb.WriteString("      js_set $mesh_in_auth_deny main.authDeny;\n")
	lb.WriteString("      if ($mesh_in_auth_deny = \"1\") { return 401; }\n")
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
	lb.WriteString("      proxy_pass http://mesh_in_gateway;\n")
	var b strings.Builder
	b.WriteString("load_module /usr/lib/nginx/modules/ngx_http_js_module.so;\n")
	b.WriteString("worker_processes 1;\n")
	b.WriteString("error_log /var/log/nginx/error.log warn;\n")
	b.WriteString("pid /tmp/nginx-mesh-in.pid;\n")
	b.WriteString("events { worker_connections 1024; }\n")
	b.WriteString("http {\n")
	b.WriteString("  access_log off;\n")
	// nginx -c replaces the image's main config, so nothing seeds a body limit
	// and the built-in 1m default would reject every upload above it with 413.
	b.WriteString(fmt.Sprintf("  client_max_body_size %s;\n", constants.MeshInMaxBodySize))
	b.WriteString("  js_import main from /tmp/mesh-in/bearer.js;\n")
	// Pool only idle upstream connections. Host and caller identity are set
	// per request. Upgraded streams leave the HTTP keepalive pool.
	b.WriteString(fmt.Sprintf("  upstream mesh_in_gateway {\n    server %s:%d;\n", in.GatewayHost, in.GatewayHTTPPort))
	b.WriteString("    keepalive 16;\n    keepalive_timeout 30s;\n    keepalive_requests 1000;\n  }\n")
	b.WriteString("  map $http_upgrade $connection_upgrade {\n")
	b.WriteString("    default upgrade;\n")
	b.WriteString("    ''      '';\n")
	b.WriteString("  }\n")
	b.WriteString("  server {\n")
	b.WriteString(fmt.Sprintf("    listen %d;\n", in.HTTPListenPort))
	b.WriteString("    server_name _;\n")
	b.WriteString("    location / {\n")
	b.WriteString(lb.String())
	b.WriteString("    }\n  }\n}\n")
	return b.String()
}
