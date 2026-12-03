import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { createContext, runInContext } from 'node:vm';
import test from 'node:test';
import { resolveConfig } from 'vitepress';
import { analyticsHead } from './analytics.mjs';

const paths = ["/docs/manual/overview","/docs/zh/manual/overview","/docs/1.12.4/manual/overview"];
const source = analyticsHead[0][2];

// Execute the shipped inline script without loading Google or sending real hits.
function page(url, existingGtag = false) {
  const scripts = [];
  const queue = [{ event: 'existing-consent-state' }];
  const window = { dataLayer: queue };
  if (existingGtag) window.gtag = function () { queue.push(arguments); };
  const context = createContext({
    window,
    location: new URL(url),
    document: {
      getElementById: (id) => scripts.find((script) => script.id === id),
      createElement: () => ({}),
      head: { appendChild: (script) => scripts.push(script) },
    },
  });
  return {
    window, queue, scripts, context,
    run: () => runInContext(source, context),
    commands: () => queue.slice(1).map((command) => Array.from(command)),
  };
}

function assertOneInitialization(p) {
  const commands = p.commands();
  assert.deepEqual(commands.map((command) => command[0]), ['js', 'config', 'config']);
  assert.deepEqual(commands.slice(1), [
    ['config', 'G-GMCVWRBP24'],
    ['config', 'AW-17601736374'],
  ]);
  assert.equal(p.scripts.length, 1);
  assert.equal(p.scripts[0].src, 'https://www.googletagmanager.com/gtag/js?id=G-GMCVWRBP24');
  assert.equal(p.scripts[0].async, true);
}

test('production pages initialize GA4 and Ads once without manual events', () => {
  for (const path of paths) {
    const p = page('https://www.olares.com' + path);
    p.run();
    assertOneInitialization(p);
    assert.equal(p.window.dataLayer, p.queue);
    assert.deepEqual(p.queue[0], { event: 'existing-consent-state' });
  }
});

test('preview, localhost, HTTP, other hosts and out-of-scope paths send nothing', () => {
  for (const url of [
    'http://localhost:5173/docs/',
    'https://preview.vercel.app/docs/',
    'https://new.olares.com/docs/',
    'https://shop.olares.com/docs/',
    'http://www.olares.com/docs/',
    'https://www.olares.com/',
    'https://www.olares.com/docs-other/',
  ]) {
    const p = page(url);
    p.run();
    assert.deepEqual(p.commands(), [], url);
    assert.equal(p.scripts.length, 0, url);
    assert.equal(p.window.gtag, undefined, url);
  }
});

test('re-execution and SPA navigation do not reconfigure or emit events', () => {
  const p = page('https://www.olares.com' + paths[0], true);
  const originalGtag = p.window.gtag;
  p.run();
  p.run();
  for (const path of [...paths, ...paths.toReversed()]) {
    p.context.location = new URL('https://www.olares.com' + path);
    p.run();
  }
  assert.equal(p.window.gtag, originalGtag);
  assertOneInitialization(p);
  // Even if the script node is removed, the document must not initialize again.
  p.scripts.length = 0;
  p.run();
  assert.equal(p.commands().length, 3);
  assert.equal(p.scripts.length, 0);
});

test('a fresh document initializes again, without a persistent storage lock', () => {
  for (let reload = 0; reload < 2; reload++) {
    const p = page('https://www.olares.com' + paths[0]);
    p.run();
    assertOneInitialization(p);
  }
});

test('VitePress has one guarded analytics entry and no old unguarded loader', async () => {
  const config = await resolveConfig(fileURLToPath(new URL('..', import.meta.url)), 'build');
  const entries = config.site.head.filter(([tag, attrs, text = '']) =>
    tag === 'script' && /googletagmanager|G-GMCVWRBP24|AW-17601736374/.test((attrs.src || '') + text));
  assert.deepEqual(entries, analyticsHead);
});

