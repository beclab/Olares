/**
 * Resolve a router URL against redirect rules relative to the docs root.
 * Keep the deployment prefix, including any archived version, on the result.
 * @param {string} href
 * @param {string} base
 * @param {Record<string, string>} redirects
 * @returns {string | null}
 */
export function resolveClientRedirect(href, base, redirects) {
  const url = new URL(href, 'https://docs.invalid');
  const prefix = base.endsWith('/') ? base : `${base}/`;
  let path;
  if (url.pathname === prefix.slice(0, -1)) {
    path = '/';
  } else if (url.pathname.startsWith(prefix)) {
    path = `/${url.pathname.slice(prefix.length)}`;
  } else {
    return null;
  }

  const target = redirects[path.replace(/\.html$/i, '')];
  if (!target) return null;

  const destination = new URL(prefix + target.replace(/^\//, ''), url.origin);
  // An explicit query or anchor in the redirect rule takes precedence.
  if (!destination.search) destination.search = url.search;
  if (!destination.hash) destination.hash = url.hash;
  return destination.pathname + destination.search + destination.hash;
}
