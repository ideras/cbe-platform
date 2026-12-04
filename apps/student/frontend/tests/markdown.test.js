import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isMarkdownPath, resolveAddress } from '../src/workspace/markdown.js';

test('a Markdown file is one whose name ends in .md or .markdown', () => {
  for (const path of ['README.md', 'docs/Guía.MD', 'notes.markdown', 'a/b/c.Markdown']) assert.ok(isMarkdownPath(path), path);
  for (const path of ['md', 'README', 'x.mdx', 'x.md.bak', 'docs.md/main.c', '', null]) assert.ok(!isMarkdownPath(path), String(path));
});

test('a relative address is read from the document’s folder, and one with / from the workspace', () => {
  assert.deepEqual(resolveAddress('docs/guide.md', 'lexer.md'), { kind: 'file', path: 'docs/lexer.md', anchor: '' });
  assert.deepEqual(resolveAddress('docs/guide.md', './img/dfa.svg'), { kind: 'file', path: 'docs/img/dfa.svg', anchor: '' });
  assert.deepEqual(resolveAddress('docs/guide.md', '../src/lexer.cpp'), { kind: 'file', path: 'src/lexer.cpp', anchor: '' });
  assert.deepEqual(resolveAddress('docs/guide.md', '/src/main.cpp'), { kind: 'file', path: 'src/main.cpp', anchor: '' });
  assert.deepEqual(resolveAddress('README.md', 'docs/gu%C3%ADa.md#uso-del-lexer'), { kind: 'file', path: 'docs/guía.md', anchor: 'uso-del-lexer' });
  assert.deepEqual(resolveAddress('README.md', 'docs/a%20b.md?raw=1#x'), { kind: 'file', path: 'docs/a b.md', anchor: 'x' });
  assert.deepEqual(resolveAddress('README.md', 'docs//x.md'), { kind: 'file', path: 'docs/x.md', anchor: '' });
});

test('an address of a heading, a folder, the Internet or outside /work is said to be so', () => {
  assert.deepEqual(resolveAddress('docs/guide.md', '#introducci%C3%B3n'), { kind: 'anchor', anchor: 'introducción' });
  assert.deepEqual(resolveAddress('docs/guide.md', '#'), { kind: 'anchor', anchor: '' });
  assert.deepEqual(resolveAddress('docs/guide.md', 'img/'), { kind: 'folder', path: 'docs/img' });
  assert.deepEqual(resolveAddress('docs/guide.md', '..'), { kind: 'folder', path: '' });
  assert.deepEqual(resolveAddress('docs/guide.md', '../..'), { kind: 'outside' });
  assert.deepEqual(resolveAddress('README.md', '../etc/passwd'), { kind: 'outside' });
  for (const address of ['https://example.org/a.md', 'HTTP://x', 'mailto:prof@example.org', '//example.org/x.png', 'javascript:alert(1)', 'file:///etc/passwd', 'data:text/html,x']) {
    assert.equal(resolveAddress('README.md', address).kind, 'external', address);
  }
  assert.deepEqual(resolveAddress('README.md', 'data:image/png;base64,iVBORw0KGgo='), { kind: 'data', address: 'data:image/png;base64,iVBORw0KGgo=' });
  for (const address of ['', '   ', null, '%E0%A4%A', '#%E0%A4%A', 'a\\b.md', 'a%00.md']) assert.equal(resolveAddress('README.md', address).kind, 'none', String(address));
});

