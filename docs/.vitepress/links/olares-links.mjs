// Markdown and hand-written HTML both become Vue templates in VitePress.
// Process static anchors at compile time so SSR and client navigation agree.
const origin = 'https://www.olares.com';
const legacyPaths = new Map([
  ['blog.olares.com', '/blog'],
  ['market.olares.com', '/market'],
  ['docs.olares.com', '/docs'],
  ['space.olares.com', '/space'],
]);

function publicUrl(href) {
  if (!/^https:\/\//i.test(href)) return;
  let url;
  try {
    url = new URL(href);
  } catch {
    return;
  }
  if (url.username || url.password || url.port) return;
  const prefix = legacyPaths.get(url.hostname);
  if (prefix) {
    let path = url.pathname;
    if (prefix === '/docs') {
      path = path === '/' ? '/manual/overview' : path.replace(/\.html$/, '');
    }
    return origin + prefix + path + url.search + url.hash;
  }
  if (url.origin === origin) return href;
}

export function transformOlaresLink(node) {
  if (node.tag !== 'a') return;
  const attr = name => node.props.find(prop => prop.name === name)?.value;
  const href = attr('href');
  if (!href) return;
  const canonical = publicUrl(href.content);
  if (!canonical) return;
  href.content = canonical;

  // Keep the author's explicit policy and all unrelated relationship tokens.
  const rel = attr('rel');
  if (!rel || attr('referrerpolicy')) return;
  const tokens = rel.content.split(/\s+/).filter(Boolean);
  if (!tokens.some(token => token.toLowerCase() === 'noreferrer')) return;
  const kept = tokens.filter(token => token.toLowerCase() !== 'noreferrer');
  if (!kept.some(token => token.toLowerCase() === 'noopener')) kept.push('noopener');
  rel.content = kept.join(' ');
}
