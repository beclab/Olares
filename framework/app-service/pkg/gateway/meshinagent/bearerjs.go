package meshinagent

import "fmt"

// SharedHostsHeader identifies a complete, durable HTTP authorization projection.
const SharedHostsHeader = "# olares-shared-hosts-v1\n"

func BearerJS() string {
	return fmt.Sprintf(`var fs = require('fs');
const JWT_PATH = '%s';
const AUTH_HOSTS_FILE = '%s';
const HOSTS_HEADER = %q;
const CACHE_TTL_MS = 5000;
let cachedAuthHosts = null;
let cachedAuthAtMs = 0;
function nowMs() { return Date.now(); }
function normalizeHost(v) { return (v || '').toString().trim().toLowerCase().replace(/:80$/, '').replace(/\.$/, ''); }
`+authFunctions+`export default {readJWT,callerJwt,authDeny};
`, JWTSecretMountPath+"/token", HostsMountPath+"/"+SharedHostsFileName, SharedHostsHeader)
}

// Reject unreadable, legacy or incomplete HTTP projections.
const authFunctions = `function parseHosts(content) {
  const out = Object.create(null);
  if (HOSTS_HEADER && !content.startsWith(HOSTS_HEADER)) { return out; }
  const lines = content.split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].trim().toLowerCase();
    if (!line || line.startsWith('#')) { continue; }
    out[line] = true;
  }
  return out;
}

function reloadAuthHosts() {
  const now = nowMs();
  if (cachedAuthHosts === null || now - cachedAuthAtMs >= CACHE_TTL_MS || now < cachedAuthAtMs) {
    try {
      cachedAuthHosts = parseHosts(fs.readFileSync(AUTH_HOSTS_FILE, 'utf8'));
    } catch (e) {
      cachedAuthHosts = Object.create(null);
    }
    cachedAuthAtMs = now;
  }
  return cachedAuthHosts;
}

function readJWT(r) {
  try {
    var t = fs.readFileSync(JWT_PATH);
    if (t === undefined || t === null) { return ''; }
    return t.toString().replace(/\s+$/g, '');
  } catch (e) {
    return '';
  }
}

function jwtEligible(host) {
  if (!host) { return false; }
  const hosts = reloadAuthHosts();
  return !!hosts[host];
}

function callerJwt(r) {
  const host = normalizeHost(r.headersIn.host || r.variables.host || '');
  if (!jwtEligible(host)) { return ''; }
  return readJWT(r);
}

function authDeny(r) {
  const host = normalizeHost(r.headersIn.host || r.variables.host || '');
  if (!jwtEligible(host)) { return '0'; }
  // Use the same request-scoped js_set value as proxy_set_header.
  // A projected Secret can rotate between two independent reads.
  if (!r.variables.mesh_in_caller_jwt) { return '1'; }
  return '0';
}

`
