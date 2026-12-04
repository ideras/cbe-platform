// Pictures that are not text, from their bytes (docs/workspace/student-ide.md, "Pictures"; docs/workspace/proctor-view.md, "Files"): a
// PNG a program saved (cv2.imwrite, plt.savefig), a JPEG, a GIF that plays, a WebP, a BMP, an ICO, and the PBM, PGM and PPM pictures of
// netpbm.js. The student's IDE reads them from the workspace (its image.js), the proctor's review from the server; both draw them with
// PictureView from a data: address made here, never put into the page: the file is the student's, and an image runs no script and loads
// nothing from elsewhere. The pages' Content-Security-Policy allows data: images and no blob: ones. Everything here is pure.

import { looksLikeSvg, svgDataUri } from './picture.js';
import { looksLikeNetpbm, decodeNetpbm, bmpOf, NetpbmError } from './netpbm.js';

const MiB = 1024 * 1024;
// The largest picture shown (agentproto.MaxPictureBytes, and the server's workspace.MaxViewedPicture).
export const PICTURE_LIMIT = 10 * MiB;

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
