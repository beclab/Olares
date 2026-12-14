import test from 'node:test';
import assert from 'node:assert/strict';
import { resolveClientRedirect } from './client-redirects.mjs';

const rules = {
  '/': '/manual/overview',
  '/manual/olares/vault': '/manual/olares/vault/vault-items',
  '/manual/olares/vault/': '/manual/olares/vault/vault-items',
  '/manual/olares/vault/index': '/manual/olares/vault/vault-items',
  '/zh/manual/olares/vault/': '/zh/manual/olares/vault/vault-items',
  '/one/vault': '/manual/olares/vault/vault-items',
  '/zh/one/vault': '/zh/manual/olares/vault/vault-items',
  '/developer/cli-log-in': '/developer/cli-install#log-in-to-olares',
};

for (const base of ['/', '/docs/', '/docs/1.12.4/']) {
  test(`Vault redirects retain the ${base} deployment prefix`, () => {
    for (const route of ['manual/olares/vault', 'manual/olares/vault/', 'manual/olares/vault/index', 'one/vault']) {
      assert.equal(
        resolveClientRedirect(base + route, base, rules),
        base + 'manual/olares/vault/vault-items',
      );
    }
    for (const route of ['zh/manual/olares/vault/', 'zh/one/vault']) {
      assert.equal(
        resolveClientRedirect(base + route, base, rules),
        base + 'zh/manual/olares/vault/vault-items',
      );
    }
  });
}

test('HTML aliases preserve query parameters and anchors', () => {
  assert.equal(
    resolveClientRedirect('/docs/one/vault.html?from=search#manage-vault-items', '/docs/', rules),
    '/docs/manual/olares/vault/vault-items?from=search#manage-vault-items',
  );
});

test('absolute router URLs resolve against the same rules', () => {
  assert.equal(
    resolveClientRedirect('https://www.olares.com/docs/manual/olares/vault/', '/docs/', rules),
    '/docs/manual/olares/vault/vault-items',
  );
});

test('explicit destination anchors take precedence over incoming anchors', () => {
  assert.equal(
    resolveClientRedirect('/docs/developer/cli-log-in?from=search#old-section', '/docs/', rules),
    '/docs/developer/cli-install?from=search#log-in-to-olares',
  );
});

test('unmatched and out-of-base routes are left alone', () => {
  for (const route of ['/docs/manual/olares/vault/vault-items', '/docs/unknown', '/manual/olares/vault/', '/docs-other/manual/olares/vault/']) {
    assert.equal(resolveClientRedirect(route, '/docs/', rules), null);
  }
});

test('the docs root redirects with or without a trailing slash', () => {
  for (const route of ['/docs', '/docs/']) {
    assert.equal(resolveClientRedirect(route, '/docs/', rules), '/docs/manual/overview');
  }
});
