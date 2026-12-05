import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isImagePath, isNetpbmPath, isBinaryImagePath, pictureType, pictureFromBytes, bytesToBase64, base64ToBytes, formatSize, PICTURE_LIMIT }
  from '../../../../shared/theme/picture/bytes.js';
import { pictureProblem, readFileBytes, readPicture, PIECE } from '../src/workspace/image.js';

const PNG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
const codes = text => [...text].map(c => c.charCodeAt(0));

test('a picture that is not text is known by its name, in any case', () => {
  for (const path of ['salida.png', 'out/foto.JPG', 'a.jpeg', 'anim.gif', 'x.webp', 'x.bmp', 'favicon.ico', 'lena.ppm', 'gray.PGM', 'bits.pbm', 'any.pnm']) {
    assert.ok(isImagePath(path), path);
  }
  for (const path of ['a.svg', 'a.png.txt', 'png', 'a.tiff', 'main.cpp', '', null, undefined]) assert.ok(!isImagePath(path), String(path));
  assert.ok(isNetpbmPath('lena.ppm') && !isNetpbmPath('a.png'));
  assert.ok(isBinaryImagePath('a.png') && !isBinaryImagePath('lena.ppm'), 'a netpbm picture may be text');
});

test('a picture’s kind is in its first bytes, not its name', () => {
  assert.equal(pictureType([...PNG, 0]), 'image/png');
  assert.equal(pictureType([0xff, 0xd8, 0xff, 0xe0]), 'image/jpeg');
  assert.equal(pictureType(codes('GIF89a')), 'image/gif');
  assert.equal(pictureType(codes('GIF87a')), 'image/gif');
  assert.equal(pictureType(codes('RIFF\0\0\0\0WEBPVP8 ')), 'image/webp');
  assert.equal(pictureType(codes('BM\0\0\0\0\0\0\0\0\0\0\0\0\x28\0\0\0')), 'image/bmp');
  assert.equal(pictureType([0, 0, 1, 0, 1, 0]), 'image/x-icon');
  assert.equal(pictureType(codes('P6\n2 2\n255\n')), 'image/x-portable-anymap');
  for (const bytes of [[], [0x89, 0x50], codes('GIF88a'), codes('RIFF\0\0\0\0WAVE'), codes('<svg/>'), codes('BM hello world, a text'), [0, 0, 1, 0, 0, 0], codes('P7\n')]) {
    assert.equal(pictureType(bytes), '', String(bytes));
  }
});

test('bytes and base64, for a picture of any size', () => {
  const large = Uint8Array.from({ length: 200_000 }, (_, i) => (i * 31) % 256);
  assert.equal(bytesToBase64(large), Buffer.from(large).toString('base64'));
  assert.deepEqual(base64ToBytes(Buffer.from(large).toString('base64')), large);
  assert.deepEqual(base64ToBytes(''), new Uint8Array(0));
  for (const bad of ['abc', 'a b=', '****']) assert.equal(base64ToBytes(bad), null, bad);
  assert.deepEqual(base64ToBytes(null), new Uint8Array(0), 'no data is an empty piece');
});

test('the size of a file, as a file manager says it', () => {
  assert.equal(formatSize(512), '512 bytes');
  assert.equal(formatSize(473_000), '473 KB');
  assert.equal(formatSize(8_400_000), '8.4 MB');
});

test('the bytes of a picture become its address, or say why not', () => {
  const png = Uint8Array.from([...PNG, 1, 2, 3]);
  assert.deepEqual(pictureFromBytes(png), { src: `data:image/png;base64,${Buffer.from(png).toString('base64')}`, format: 'PNG' });
  const svg = new TextEncoder().encode('<?xml version="1.0"?>\n<svg xmlns="x"><text>Autómata #1</text></svg>');
  assert.match(pictureFromBytes(svg).src, /^data:image\/svg\+xml;charset=utf-8,%3C%3Fxml/);
  assert.match(pictureFromBytes(svg).src, /Aut%C3%B3mata%20%231/);
  // A PPM becomes the BMP the webview draws.
  const ppm = pictureFromBytes(Uint8Array.from([...codes('P6 2 1 255\n'), 255, 0, 0, 0, 0, 255]));
  assert.match(ppm.src, /^data:image\/bmp;base64,Qk/);
  assert.deepEqual([ppm.format, ppm.width, ppm.height], ['PPM (P6)', 2, 1]);
  assert.match(pictureFromBytes(Uint8Array.from(codes('P6 2 2 255\n\x01'))).problem, /ends before its last pixel/);
  assert.match(pictureFromBytes(new TextEncoder().encode('int main() {}')).problem, /not a PNG, JPEG, GIF, WebP, BMP, ICO, PBM, PGM, PPM or SVG/);
  for (const empty of [new Uint8Array(0), null]) assert.equal(pictureFromBytes(empty).problem, 'the file is empty');
});

test('a picture that could not be read says why', () => {
  assert.match(pictureProblem({ code: 'NOT_FOUND' }), /not in the workspace/);
  assert.match(pictureProblem({ code: 'TOO_LARGE' }), /larger than 10 MiB/);
  assert.match(pictureProblem({ code: 'BAD_REQUEST', message: 'unknown request type "fs.read_bytes"' }), /SVG pictures only/);
  assert.match(pictureProblem({ code: 'CHANGING' }), /being written/);
  assert.equal(pictureProblem({ code: 'IO', message: 'disk on fire' }), 'disk on fire');
  assert.match(pictureProblem(undefined), /could not be read/);
});

// A workspace of files, answering fs.read_bytes as the agent does: a piece, the whole size, and a version that says when the file changed.
// `before(request)` runs as each request is answered, to change the file in the middle of a read.
function workspace(files, before = () => {}) {
  const asked = [];
  const versions = new Map();
  const call = async (type, fields) => {
    asked.push({ type, ...fields });
    before(fields, asked.length);
    const file = files[fields.path];
    if (file === undefined) return { ok: false, code: 'NOT_FOUND', message: 'no such file' };
    if (typeof file === 'object' && !(file instanceof Uint8Array)) return file; // an answer of its own
    if (type === 'fs.read') return { ok: true, content: file, version: 'sha256:x' };
    if (file.length > PICTURE_LIMIT) return { ok: false, code: 'TOO_LARGE', message: 'too large' };
    if (!versions.has(file)) versions.set(file, `stat:${versions.size + 1}`);
    const piece = file.subarray(fields.offset, fields.offset + (fields.length || PIECE));
    return { ok: true, data: piece.length ? Buffer.from(piece).toString('base64') : undefined, size: file.length || undefined, version: versions.get(file) };
  };
  return { call, asked };
}

test('a file is read in pieces of 1 MiB, all of one version', async () => {
  const file = Uint8Array.from({ length: 2.5 * PIECE }, (_, i) => i % 251);
  const { call, asked } = workspace({ 'out/salida.png': file });
  const seen = [];
  const read = await readFileBytes(call, 'out/salida.png', { onProgress: (got, size) => seen.push([got, size]) });
  assert.deepEqual(read.bytes, file);
  assert.equal(read.size, file.length);
  assert.equal(read.version, 'stat:1');
  assert.deepEqual(asked.map(request => [request.type, request.offset, request.length]), [['fs.read_bytes', 0, PIECE], ['fs.read_bytes', PIECE, PIECE], ['fs.read_bytes', 2 * PIECE, PIECE]]);
  assert.deepEqual(seen, [[PIECE, file.length], [2 * PIECE, file.length], [file.length, file.length]]);
  const empty = await readFileBytes(workspace({ 'e.png': new Uint8Array(0) }).call, 'e.png');
  assert.deepEqual([empty.bytes.length, empty.size], [0, 0]);
});

test('a file that changes between two pieces is read again from the start; one that keeps changing is being written', async () => {
  const files = { 'a.png': Uint8Array.from({ length: PIECE + 10 }, () => 1) };
  const changeOnce = (fields, count) => { if (count === 2) files['a.png'] = Uint8Array.from({ length: PIECE + 10 }, () => 2); };
  const once = workspace(files, changeOnce);
  const read = await readFileBytes(once.call, 'a.png');
  assert.ok(read.bytes.every(byte => byte === 2), 'the file as it is after the change');
  assert.deepEqual(once.asked.map(request => request.offset), [0, PIECE, 0, PIECE]);

  const always = { 'a.png': Uint8Array.from({ length: PIECE + 10 }, () => 1) };
  const busy = workspace(always, fields => { if (fields.offset > 0) always['a.png'] = always['a.png'].slice(); });
  const never = await readFileBytes(busy.call, 'a.png');
  assert.deepEqual([never.bytes, never.code], [undefined, 'CHANGING']);
  assert.equal(busy.asked.length, 6, 'three tries of two pieces');

  // The agent's own word for it, when the file changed while one piece was read.
  let conflicts = 1;
  const agent = workspace({ 'b.png': Uint8Array.from([...PNG]) }, () => {});
  const call = async (type, fields) => (conflicts-- > 0 ? { ok: false, code: 'CONFLICT', message: 'the file kept changing' } : agent.call(type, fields));
  assert.deepEqual((await readFileBytes(call, 'b.png')).bytes, Uint8Array.from(PNG));
});

test('a premature empty piece restarts the transfer without reporting progress for that piece', async () => {
  const replies = [
    { data: 'AQ==', size: 3, version: 'v1' },
    { size: 3, version: 'v1' },
    { data: 'Ag==', size: 2, version: 'v2' },
    { data: 'Aw==', size: 2, version: 'v2' },
  ];
  const offsets = [], progress = [];
  const call = async (_type, { offset }) => { offsets.push(offset); return { ok: true, ...replies.shift() }; };
  const read = await readFileBytes(call, 'a.png', { tries: 2, onProgress: (got, size) => progress.push([got, size]) });
  assert.deepEqual(read, { bytes: Uint8Array.of(2, 3), size: 2, version: 'v2' });
  assert.deepEqual(offsets, [0, 1, 0, 1]);
  assert.deepEqual(progress, [[1, 3], [1, 2], [2, 2]]);
});

test('malformed bytes end a read without retrying or reporting progress', async () => {
  const { call, asked } = workspace({ 'a.png': { ok: true, data: '***', size: 3, version: 'v1' } });
  const progress = [];
  assert.deepEqual(await readFileBytes(call, 'a.png', { onProgress: (...piece) => progress.push(piece) }),
    { code: 'BAD_DATA', problem: 'it could not be read', retry: false });
  assert.equal(asked.length, 1);
  assert.deepEqual(progress, []);
});

test('a file too large, missing, refused by an old agent or out of reach says so', async () => {
  const large = workspace({ 'big.png': { ok: true, data: Buffer.from(PNG).toString('base64'), size: PICTURE_LIMIT + 1, version: 'stat:1' } });
  const big = await readFileBytes(large.call, 'big.png');
  assert.deepEqual([big.code, big.retry, large.asked.length], ['TOO_LARGE', false, 1]);
  assert.match(big.problem, /larger than 10 MiB/);
  assert.deepEqual(await readFileBytes(workspace({}).call, 'gone.png'), { code: 'NOT_FOUND', problem: 'the file is not in the workspace', retry: false });
  const old = await readFileBytes(workspace({ 'a.png': { ok: false, code: 'BAD_REQUEST', message: 'the fs.read_bytes message is not valid: unknown field "offset"' } }).call, 'a.png');
  assert.deepEqual([old.code, old.problem], ['BAD_REQUEST', 'this workspace can show SVG pictures only']);
  const starting = await readFileBytes(workspace({ 'a.png': { ok: false, code: 'UNAVAILABLE', message: 'starting' } }).call, 'a.png');
  assert.deepEqual([starting.code, starting.retry], ['UNAVAILABLE', true]);
  const offline = await readFileBytes(async () => { throw new Error('not connected'); }, 'a.png');
  assert.deepEqual([offline.code, offline.retry], ['OFFLINE', true]);
  const garbled = await readFileBytes(workspace({ 'a.png': { ok: true, data: '***', size: 3, version: 'v' } }).call, 'a.png');
  assert.equal(garbled.code, 'BAD_DATA');
});

test('a document’s picture: an SVG read as text, any other as bytes', async () => {
  const { call, asked } = workspace({ 'docs/dfa.svg': '<svg xmlns="http://www.w3.org/2000/svg"/>', 'docs/out.png': Uint8Array.from([...PNG, 7]), 'docs/notes.svg': 'hello' });
  assert.match((await readPicture(call, 'docs/dfa.svg')).src, /^data:image\/svg\+xml/);
  assert.match((await readPicture(call, 'docs/out.png')).src, /^data:image\/png;base64,/);
  assert.deepEqual(asked.map(request => request.type), ['fs.read', 'fs.read_bytes']);
  assert.equal((await readPicture(call, 'docs/notes.svg')).problem, 'it is not an SVG picture');
  assert.deepEqual(await readPicture(call, 'docs/missing.png'), { problem: 'the file is not in the workspace', retry: false });
  assert.deepEqual(await readPicture(async () => { throw new Error('x'); }, 'docs/dfa.svg'), { problem: 'the workspace is not connected', retry: true });
});
