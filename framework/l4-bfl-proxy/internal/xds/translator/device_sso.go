package translator

import (
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	luav3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/lua/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
)

// Scope the filter by virtual host, not by Host string. A third-party app may
// legitimately use these paths. Keep the existing response Lua filter separate:
// it must continue to run after ext_authz, including registry overrides.
const deviceSSOFilter = "olares.device_sso"

// Mirror the two retired locations in 00-device-access.conf. Change :path before
// RBAC and ext_authz so the log, authorization URL and login redirect agree.
// A nonempty suffix still hits the retired DELETE handler, never /device/:id.
const deviceSSOScript = `
local function retired(path)
  path = string.lower(string.match(path, "^[^?#]*"))
  if path == "/sso_token" or path == "/sso_token/" then
    return "/sso_token"
  end
  if path == "/api/device/sso" then
    return "/api/device/sso"
  end
  if string.find(path, "/api/device/sso/", 1, true) == 1 then
    return "/api/device/sso/retired"
  end
end

function envoy_on_request(handle)
  local headers = handle:headers()
  local uri = headers:get(":path")
  local clean = uri and retired(uri)
  if clean and clean ~= uri then
    headers:replace(":path", clean)
  end
  local ref = headers:get("referer")
  if ref and retired((string.gsub(ref, "^%a+://[^/]+", ""))) then
    headers:remove("referer")
  end
end
`

func buildDeviceSSOFilter() *hcmv3.HttpFilter {
	return &hcmv3.HttpFilter{
		Name:     deviceSSOFilter,
		Disabled: true, // enabled only by the Settings / Desktop LuaPerRoute
		ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: mustAny(&luav3.Lua{
			SourceCodes: map[string]*corev3.DataSource{
				deviceSSOFilter: {Specifier: &corev3.DataSource_InlineString{InlineString: deviceSSOScript}},
			},
		})},
	}
}
