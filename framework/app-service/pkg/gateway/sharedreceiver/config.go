// Package sharedreceiver builds a private Shared user listener from a verified
// registration. Callers must establish workload and gateway peer isolation.
package sharedreceiver

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/constants"
	"github.com/beclab/Olares/framework/app-service/pkg/gateway/meshinagent"
	"k8s.io/apimachinery/pkg/util/validation"
)

type Principal struct{ Name, UID string }
type Binding struct {
	Namespace, Application string
	Installation, Entry    string
	Listen, Backend        int32
	Until                  time.Time
	Hosts                  map[string]Principal
	Keys                   map[string]ed25519.PublicKey
}

type object = map[string]any

func socket(host string, port int32) object {
	return object{"socket_address": object{"address": host, "port_value": port}}
}
func filter(name, typ string, fields object) object {
	fields["@type"] = "type.googleapis.com/envoy.extensions.filters.http." + typ
	return object{"name": "envoy.filters.http." + name, "typed_config": fields}
}
func lua(code string) object {
	return filter("lua", "lua.v3.Lua", object{"default_source_code": object{"inline_string": code}})
}

// Only authenticated traffic can enter this listener. Missing assertions are
// never an anonymous result, including during rollout or key rotation.
const sanitize = `
function envoy_on_request(h)
 local headers=h:headers()
 local remove={}
 local count=0
 for k,v in pairs(headers) do
  k=string.lower(k)
  if k=="x-olares-user-assertion" then
   count=count+1
   if #v>8192 or not v:match("^[%w_-]+%.[%w_-]+%.[%w_-]+$") then count=2 end
  end
  local norm=k:gsub("_","-")
  if norm=="x-olares-stream-binding" or norm=="x-bfl-user" or norm:match("^remote%-") or norm:match("^x%-caller%-") or
     norm:match("^x%-envoy%-") or norm=="x-olares-caller-jwt" or norm=="l5d-client-id" or
     norm=="x-http-method-override" or norm=="x-method-override" or norm=="x-http-method" or
     norm=="x-rewrite-url" or norm=="x-original-url" or norm=="x-original-method" or
     norm=="x-authorization" or norm=="authelia-nonce" or
     (norm=="x-olares-user-assertion" and norm~=k) then table.insert(remove,k) end
 end
 if count~=1 then h:respond({[":status"]="401"},"") return end
 for _,k in ipairs(remove) do headers:remove(k) end
end`

const authorize = `
function envoy_on_request(h)
 local headers=h:headers()
 local host=string.lower(headers:get(":authority") or ""):gsub(":%d+$","")
 local user=viewers[host]
 local meta=h:streamInfo():dynamicMetadata():get("envoy.filters.http.jwt_authn")
 local c=meta and meta.user
 -- Canary tokens have no user or application authority. This branch
 -- always terminates locally, before any user headers or allow metadata.
 if c and c.aud=="urn:olares:shared-receiver-probe" then
  local at=math.floor(h:timestamp()/1000)
  if host=="receiver.invalid" and headers:get(":path")=="/.olares/receiver" and
     headers:get(":method")=="GET" and not c.shared and not c.name and not c.sub and
     type(c.iat)=="number" and type(c.exp)=="number" and c.iat<=at+2 and
     c.exp>c.iat and c.exp-c.iat<=60 and at<c.exp and at<deadline then
   h:respond({[":status"]="204",["x-olares-probe"]="verified"},"")
  else h:respond({[":status"]="403"},"") end
  return
 end
 local scope=c and c.shared
 local path=(headers:get(":path") or ""):match("^[^?]+")
 local now=math.floor(h:timestamp()/1000)
 if not user or type(scope)~="table" or scope.installation~=installation or scope.entry~=entry or
    scope.host~=host or not path or scope.path~=path or scope.method~=headers:get(":method") or
    c.name~=user[1] or c.sub~=user[2] or c.aud~=audience or
    type(c.iat)~="number" or type(c.exp)~="number" or c.iat>now+2 or
    c.exp<=c.iat or c.exp-c.iat>60 or c.exp<=now or now>=deadline then
    h:respond({[":status"]="403"},"") return
 end
 headers:remove("x-olares-user-assertion")
 headers:replace("x-bfl-user",user[1])
 if user[3] and headers:get("upgrade") then
  headers:replace("x-olares-stream-binding",user[3])
 end
 h:streamInfo():dynamicMetadata():set("olares.receiver","allowed",true)
end`

func label(s string) bool { return len(validation.IsDNS1123Label(s)) == 0 }

// Reserve the full Pod proxy footprint before admission, including listeners
// that are not declared as container ports and proxies injected afterwards.
func reservedPort(port int32) bool {
	switch port {
	case 4140, constants.LinkerdInboundPort, constants.LinkerdAdminPort, constants.LinkerdTapPort,
		meshinagent.HTTPListenPort, 16443, 16444: // Reserve legacy listeners during rolling upgrades.
		return true
	}
	return false
}

func (b Binding) Config(now time.Time) ([]byte, error) {
	invalid := errors.New("invalid shared receiver registration")
	if !label(b.Installation) || !label(b.Entry) || !label(b.Namespace) || !label(b.Application) || strings.HasPrefix(b.Namespace, "os-") || strings.HasPrefix(b.Namespace, "user-") || b.Listen < 1024 || b.Listen > 65535 || b.Backend <= 0 || b.Backend > 65535 || b.Listen == b.Backend || reservedPort(b.Listen) || reservedPort(b.Backend) || b.Until.Unix() <= now.Unix() || len(b.Hosts) == 0 || len(b.Keys) == 0 {
		return nil, invalid
	}
	audience := b.Namespace + "/" + b.Application
	var code strings.Builder
	fmt.Fprintf(&code, "local installation=%q\nlocal entry=%q\n", b.Installation, b.Entry)
	fmt.Fprintf(&code, "local audience=%q\nlocal deadline=%d\nlocal viewers={\n", audience, b.Until.Unix())
	policy := b.streamPolicy()
	names := slices.Sorted(maps.Keys(b.Hosts))
	for _, host := range names {
		v := b.Hosts[host]
		if len(validation.IsDNS1123Subdomain(host)) != 0 || !label(v.Name) || !label(v.UID) {
			return nil, invalid
		}
		if observerEnabled() {
			fmt.Fprintf(&code, "[%q]={%q,%q,%q},\n", host, v.Name, v.UID, policy.Grants[host])
		} else {
			fmt.Fprintf(&code, "[%q]={%q,%q},\n", host, v.Name, v.UID)
		}
	}
	code.WriteString("}\n")
	code.WriteString(authorize)
	var keys []object
	ids := slices.Sorted(maps.Keys(b.Keys))
	for _, id := range ids {
		key := b.Keys[id]
		if id == "" || len(key) != ed25519.PublicKeySize {
			return nil, invalid
		}
		keys = append(keys, object{"kid": id, "alg": "EdDSA", "use": "sig", "kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(key)})
	}
	jwks, err := json.Marshal(object{"keys": keys})
	if err != nil {
		return nil, err
	}
	provider := object{"issuer": "https://auth.olares.system/user-assertion",
		"audiences": []string{audience, "urn:olares:shared-receiver-probe"}, "from_headers": []object{{"name": "x-olares-user-assertion"}},
		"forward": false, "require_expiration": true, "max_lifetime": "60s", "clock_skew_seconds": 2,
		"payload_in_metadata": "user", "local_jwks": object{"inline_string": string(jwks)}}
	jwt := filter("jwt_authn", "jwt_authn.v3.JwtAuthentication", object{"providers": object{"user": provider}, "rules": []object{{"match": object{"prefix": "/"}, "requires": object{"provider_name": "user"}}}})
	route := object{"match": object{"prefix": "/"}, "route": object{"cluster": "local", "timeout": "0s"}}
	// A Lua execution error must not authorize the request.
	gate := filter("rbac", "rbac.v3.RBAC", object{"rules": object{"action": "ALLOW", "policies": object{
		"verified": object{"permissions": []object{{"any": true}}, "principals": []object{{"metadata": object{
			"filter": "olares.receiver", "path": []object{{"key": "allowed"}}, "value": object{"bool_match": true},
		}}}},
	}}})
	routes := []object{route}
	if observerEnabled() {
		routes = []object{{"match": object{"prefix": "/", "headers": []object{{"name": "upgrade", "present_match": true}}}, "route": object{"cluster": "streams", "timeout": "0s"}}, route}
	}
	hcm := object{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager",
		"stat_prefix": "shared_receiver", "upgrade_configs": []object{{"upgrade_type": "websocket"}},
		"route_config": object{"name": "user", "virtual_hosts": []object{{"name": "shared", "domains": []string{"*"}, "routes": routes}}},
		"http_filters": []object{lua(sanitize), jwt, lua(code.String()), gate, filter("router", "router.v3.Router", object{})}}
	return b.render(hcm)
}

// closed initializes a live listener before there are viewers, keys or
// endpoints. A static direct response has no route to the application.
func (b Binding) closed() ([]byte, error) {
	if b.Listen < 1024 || b.Listen > 65535 || b.Backend < 1 || b.Backend > 65535 || b.Listen == b.Backend || reservedPort(b.Listen) || reservedPort(b.Backend) {
		return nil, errors.New("invalid bootstrap ports")
	}
	route := object{"match": object{"prefix": "/"}, "direct_response": object{"status": 403}}
	return b.render(object{"@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager",
		"stat_prefix": "shared_receiver", "route_config": object{"name": "closed", "virtual_hosts": []object{{"name": "closed", "domains": []string{"*"}, "routes": []object{route}}}},
		"http_filters": []object{filter("router", "router.v3.Router", object{})}})
}

func (b Binding) render(hcm object) ([]byte, error) {
	listener := object{"name": "shared-user", "address": socket("0.0.0.0", b.Listen),
		"filter_chains": []object{{"filters": []object{{"name": "envoy.filters.network.http_connection_manager", "typed_config": hcm}}}}}
	local := object{"name": "local", "type": "STATIC", "connect_timeout": "3s",
		"load_assignment": object{"cluster_name": "local", "endpoints": []object{{"lb_endpoints": []object{{"endpoint": object{"address": socket("127.0.0.1", b.Backend)}}}}}}}
	clusters := []object{local}
	if observerEnabled() {
		listener["metadata"] = object{"filter_metadata": object{"olares.streams": b.streamPolicy()}}
		clusters = append(clusters, object{"name": "streams", "type": "STATIC", "connect_timeout": "3s", "load_assignment": object{"cluster_name": "streams", "endpoints": []object{{"lb_endpoints": []object{{"endpoint": object{"address": object{"pipe": object{"path": streamSocket}}}}}}}}})
	}
	return json.Marshal(object{"static_resources": object{"listeners": []object{listener}, "clusters": clusters}})
}
