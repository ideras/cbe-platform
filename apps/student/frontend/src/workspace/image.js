// Pictures the IDE shows that are not text (docs/workspace/student-ide.md, "Pictures"): a PNG a program saved (cv2.imwrite, plt.savefig),
// a JPEG, a GIF that plays, a WebP, a BMP, an ICO, and the PBM, PGM and PPM pictures of netpbm.js. Each is read from the workspace as
// bytes, in pieces (fs.read_bytes), and drawn by an <img> from a data: address, never put into the page: the file comes from the
// student's container, and an image runs no script and loads nothing from elsewhere. The page's Content-Security-Policy allows data:
// images and no blob: ones. The rules here are pure, or take the way to call the workspace, for the tests.

import { isSvgPath, looksLikeSvg, svgDataUri } from './picture.js';
import { looksLikeNetpbm, decodeNetpbm, bmpOf, NetpbmError } from './netpbm.js';

const MiB = 1024 * 1024;
// The largest picture read, and the largest piece of it one request brings (agentproto.MaxPictureBytes and MaxFileBytes).
export const PICTURE_LIMIT = 10 * MiB;
export const PIECE = MiB;

// The files shown as pictures by their name, in any case: the ones the webview draws, and the netpbm ones the page reads itself. (An SVG
// is a picture too, but it is text, shown by picture.js with its source a click away.)
const raster = /\.(png|jpe?g|gif|webp|bmp|ico)$/i;
const netpbm = /\.(pbm|pgm|ppm|pnm)$/i;
export const isNetpbmPath = path => netpbm.test(String(path ?? ''));
export const isImagePath = path => raster.test(String(path ?? '')) || isNetpbmPath(path);
// A picture file that is never text: opened as a picture without being read as text first. A netpbm one may be text (P1 to P3).
export const isBinaryImagePath = path => raster.test(String(path ?? ''));

const NAMES = { 'image/png': 'PNG', 'image/jpeg': 'JPEG', 'image/gif': 'GIF', 'image/webp': 'WebP', 'image/bmp': 'BMP', 'image/x-icon': 'ICO' };
export const NETPBM = 'image/x-portable-anymap';

// The kind of picture its first bytes say it is, or ''.
export function pictureType(bytes) {
  const b = bytes ?? [];
  const starts = (...head) => head.every((value, i) => b[i] === value);
  if (starts(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)) return 'image/png';
  if (starts(0xff, 0xd8, 0xff)) return 'image/jpeg';
  if (starts(0x47, 0x49, 0x46, 0x38) && (b[4] === 0x37 || b[4] === 0x39) && b[5] === 0x61) return 'image/gif';
  if (starts(0x52, 0x49, 0x46, 0x46) && b[8] === 0x57 && b[9] === 0x45 && b[10] === 0x42 && b[11] === 0x50) return 'image/webp';
  // A BMP's header is 14 bytes, then the size of the next one (12 to 124).
  if (starts(0x42, 0x4d) && b.length >= 18 && b[14] >= 12 && b[14] <= 124 && b[15] === 0 && b[16] === 0 && b[17] === 0) return 'image/bmp';
  // An icon file: reserved 0, type 1, then how many pictures it holds (at least one).
  if (starts(0x00, 0x00, 0x01, 0x00) && (b[4] > 0 || b[5] > 0)) return 'image/x-icon';
  if (looksLikeNetpbm(b)) return NETPBM;
  return '';
}

// Bytes and base64, in pieces small enough for String.fromCharCode.
export function bytesToBase64(bytes) {
  let text = '';
  for (let at = 0; at < bytes.length; at += 0x8000) text += String.fromCharCode.apply(null, bytes.subarray(at, at + 0x8000));
  return btoa(text);
}
const base64 = /^[A-Za-z0-9+/]*={0,2}$/;
// The bytes of a base64 text, or null when it is not one.
export function base64ToBytes(data) {
  const text = data === null || data === undefined ? '' : String(data);
  if (text.length % 4 !== 0 || !base64.test(text)) return null;
  const binary = atob(text);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

// "473 KB", "8.4 MB": the size of a file as the student reads it, in the units of the file managers they know.
export function formatSize(bytes) {
  if (bytes < 1000) return `${bytes} bytes`;
  if (bytes < 1_000_000) return `${Math.round(bytes / 1000)} KB`;
  return `${(bytes / 1_000_000).toFixed(1)} MB`;
}

// The address a picture is drawn from, made from its bytes: { src, format, width?, height? } or { problem }. A netpbm picture is read
// here and drawn from the BMP it becomes; the others are drawn by the webview from their own bytes.
export function pictureFromBytes(bytes) {
  if (!bytes || bytes.length === 0) return { problem: 'the file is empty' };
  const type = pictureType(bytes);
  if (type === NETPBM) {
    try {
      const picture = decodeNetpbm(bytes);
      return { src: `data:image/bmp;base64,${bytesToBase64(bmpOf(picture))}`, format: picture.format, width: picture.width, height: picture.height };
    } catch (error) {
      if (error instanceof NetpbmError) return { problem: error.message };
      throw error;
    }
  }
  if (type) return { src: `data:${type};base64,${bytesToBase64(bytes)}`, format: NAMES[type] };
  const svg = new TextDecoder('utf-8', { fatal: false }).decode(bytes);
  if (looksLikeSvg(svg)) return { src: svgDataUri(svg), format: 'SVG' };
  return { problem: 'it is not a PNG, JPEG, GIF, WebP, BMP, ICO, PBM, PGM, PPM or SVG picture' };
}

// What a picture that could not be read says, from the agent's answer.
export function pictureProblem(reply) {
  switch (reply?.code) {
    case 'NOT_FOUND': return 'the file is not in the workspace';
    case 'TOO_LARGE': return `the file is larger than ${PICTURE_LIMIT / MiB} MiB`;
    case 'BINARY': return 'it is not an SVG picture';
    case 'BAD_PATH': return 'that is not a file';
    // An image built before the agent could send bytes, or bytes in pieces: its agent does not know the request. Its SVG pictures still show.
    case 'BAD_REQUEST': return 'this workspace can show SVG pictures only';
    case 'CONFLICT': case 'CHANGING': return 'the file is being written';
    default: return reply?.message ? String(reply.message) : 'it could not be read';
  }
}

// Reads a file of at most `limit` bytes from the workspace, in pieces of PIECE bytes: { bytes, size, version }, or { code, problem, retry }
// (retry: the workspace is starting, or not connected, and asking again later is right). `call(type, fields)` is the model's. Every piece
// says the file's version; one that differs from the first piece's (the file changed between two of them) starts the read again, and a
// file that keeps changing is CHANGING: it is read again after its next change. `onProgress(got, size)` follows the pieces.
export async function readFileBytes(call, path, { limit = PICTURE_LIMIT, onProgress = () => {}, tries = 3 } = {}) {
  try {
    for (let attempt = 0; attempt < tries; attempt += 1) {
      const pieces = [];
      let got = 0;
      let version = null;
      let size = 0;
      let changed = false;
      for (;;) {
        const reply = await call('fs.read_bytes', { path, offset: got, length: PIECE });
        if (!reply?.ok) {
          if (reply?.code === 'CONFLICT') { changed = true; break; }
          return { code: reply?.code ?? '', problem: pictureProblem(reply), retry: reply?.code === 'UNAVAILABLE' };
        }
        const piece = base64ToBytes(reply.data ?? '');
        if (piece === null) return { code: 'BAD_DATA', problem: 'it could not be read', retry: false };
        const total = reply.size ?? 0;
        if (version === null) {
          version = reply.version ?? '';
          size = total;
          if (size > limit) return { code: 'TOO_LARGE', problem: pictureProblem({ code: 'TOO_LARGE' }), retry: false };
        } else if ((reply.version ?? '') !== version || total !== size) {
          changed = true;
          break;
        }
        if (piece.length === 0) { changed = got < size; break; }
        pieces.push(piece);
        got += piece.length;
        onProgress(got, size);
        if (got >= size) break;
      }
      if (changed) continue;
      const bytes = new Uint8Array(got);
      let at = 0;
      for (const piece of pieces) { bytes.set(piece, at); at += piece.length; }
      return { bytes, size, version };
    }
    return { code: 'CHANGING', problem: pictureProblem({ code: 'CHANGING' }), retry: false };
  } catch {
    return { code: 'OFFLINE', problem: 'the workspace is not connected', retry: true };
  }
}

// A picture of a Markdown document, read from the workspace: { src } or { problem, retry }. An SVG is read as text (fs.read), which every
// agent knows; the others as bytes.
export async function readPicture(call, path) {
  if (isSvgPath(path)) {
    try {
      const reply = await call('fs.read', { path });
      if (!reply.ok) return { problem: pictureProblem(reply), retry: reply.code === 'UNAVAILABLE' };
      return looksLikeSvg(reply.content) ? { src: svgDataUri(reply.content) } : { problem: 'it is not an SVG picture' };
    } catch {
      return { problem: 'the workspace is not connected', retry: true };
    }
  }
  const read = await readFileBytes(call, path);
  if (!read.bytes) return { problem: read.problem, retry: read.retry };
  return pictureFromBytes(read.bytes);
}
