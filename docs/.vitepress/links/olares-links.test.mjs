import test from 'node:test';
import assert from 'node:assert/strict';
import { createMarkdownRenderer } from 'vitepress';
import { compileTemplate } from 'vue/compiler-sfc';
import { transformOlaresLink } from './olares-links.mjs';

const md = await createMarkdownRenderer(process.cwd(), {}, '/docs/');

function compile(source, ssr = true) {
  const result = compileTemplate({
    id: 'docs-links',
    filename: 'test.md',
    source: `<div>${source}</div>`,
    ssr,
    ssrCssVars: [],
    compilerOptions: { nodeTransforms: [transformOlaresLink] },
  });
  assert.deepEqual(result.errors, []);
  return result.code;
}

test('Markdown links to the public site keep their target and allow a referrer', () => {
  const html = md.render('[Guide](https://www.olares.com/blog/guide/)');
  for (const ssr of [true, false]) {
    const code = compile(html, ssr);
    assert.ok(code.includes('https://www.olares.com/blog/guide/'));
    assert.ok(code.includes('"_blank"'));
    assert.ok(code.includes('"noopener"'));
    assert.ok(!code.includes('noreferrer'));
  }
});

test('legacy links use the public path and keep the query and fragment', () => {
  for (const [from, to] of [
    ['blog.olares.com/post/?view=1#intro', 'blog/post/?view=1#intro'],
    ['market.olares.com', 'market/'],
    ['space.olares.com/', 'space/'],
    ['docs.olares.com/', 'docs/manual/overview'],
    ['docs.olares.com/zh/manual/overview.html#more', 'docs/zh/manual/overview#more'],
  ]) {
    const code = compile(md.render('[Link](https://' + from + ')'));
    assert.ok(code.includes('href="https://www.olares.com/' + to + '"'));
    assert.ok(code.includes('rel="noopener"'));
  }
});

test('HTML cards keep other relationship tokens and explicit policies', () => {
  const html = '<a href="https://www.olares.com/forum/" rel="nofollow NOREFERRER noopener">Forum</a>';
  assert.ok(compile(html).includes('rel="nofollow noopener"'));
  const privateLink = html.replace('<a ', '<a referrerpolicy="no-referrer" ');
  assert.ok(compile(privateLink).includes('rel="nofollow NOREFERRER noopener"'));
});

test('third-party links, other hosts and relative links are left alone', () => {
  for (const host of ['github.com', 'shop.olares.com', 'private.olares.com',
    'www.olares.com.example.org', 'www.olares.com:8443', 'www.olares.com@other.example']) {
    const code = compile(md.render('[External](https://' + host + '/)'));
    assert.ok(code.includes('rel="noreferrer"'), host);
  }
  const internal = compile(md.render('[Next](./guide.md#start)'));
  assert.ok(internal.includes('href="./guide.html#start"'));
  assert.ok(!internal.includes('_blank'));
});
