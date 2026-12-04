import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isMarkdownPath, resolveAddress, pictureType, pictureFromData, pictureProblem } from '../src/workspace/markdown.js';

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

test('a picture’s kind is in its first bytes, not its name', () => {
  assert.equal(pictureType([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0]), 'image/png');
  assert.equal(pictureType([0xff, 0xd8, 0xff, 0xe0]), 'image/jpeg');
  assert.equal(pictureType([...'GIF89a'].map(c => c.charCodeAt(0))), 'image/gif');
  assert.equal(pictureType([...'GIF87a'].map(c => c.charCodeAt(0))), 'image/gif');
  assert.equal(pictureType([...'RIFF\0\0\0\0WEBPVP8 '].map(c => c.charCodeAt(0))), 'image/webp');
  for (const bytes of [[], [0x89, 0x50], [...'GIF88a'].map(c => c.charCodeAt(0)), [...'RIFF\0\0\0\0WAVE'].map(c => c.charCodeAt(0)), [...'<svg/>'].map(c => c.charCodeAt(0))]) {
    assert.equal(pictureType(bytes), '');
  }
});

test('the bytes the agent sent become a picture’s address, or say why not', () => {
  const png = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3]).toString('base64');
  assert.deepEqual(pictureFromData(png), { src: `data:image/png;base64,${png}` });
  const svg = Buffer.from('<?xml version="1.0"?>\n<svg xmlns="x"><text>Autómata #1</text></svg>').toString('base64');
  assert.match(pictureFromData(svg).src, /^data:image\/svg\+xml;charset=utf-8,%3C%3Fxml/);
  assert.match(pictureFromData(svg).src, /Aut%C3%B3mata%20%231/);
  assert.match(pictureFromData(Buffer.from('int main() {}').toString('base64')).problem, /not a PNG, JPEG, GIF, WebP or SVG/);
  for (const bad of ['abc', 'a b=', '****']) assert.match(pictureFromData(bad).problem, /could not be read/, bad);
  for (const empty of ['', null]) assert.equal(pictureFromData(empty).problem, 'the file is empty');
});

test('a picture that could not be read says why', () => {
  assert.match(pictureProblem({ code: 'NOT_FOUND' }), /not in the workspace/);
  assert.match(pictureProblem({ code: 'TOO_LARGE' }), /larger than 1 MiB/);
  assert.match(pictureProblem({ code: 'BAD_REQUEST', message: 'unknown request type "fs.read_bytes"' }), /SVG pictures only/);
  assert.equal(pictureProblem({ code: 'IO', message: 'disk on fire' }), 'disk on fire');
  assert.match(pictureProblem(undefined), /could not be read/);
});
