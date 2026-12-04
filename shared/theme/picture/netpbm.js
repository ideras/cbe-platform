// PBM, PGM and PPM pictures (Netpbm, P1 to P6): what a program of an image-processing course writes with a few lines of its own, and
// what no webview draws (docs/workspace/student-ide.md, "Pictures"). The page reads one, then writes the same pixels as a BMP, which every
// webview draws: a BMP has no colour profile, so each pixel keeps its exact value, and it is about the size of the file it is made from
// (one bit a pixel for PBM, a byte for PGM, three for PPM). The rules here are pure, for the tests.
//
// Formats, as netpbm.sourceforge.net describes them: a magic number (P1 PBM, P2 PGM, P3 PPM as text; P4, P5, P6 the same in bytes), the
// width, the height and, but for PBM, the largest value a sample may have (1 to 65535), separated by white space, with comments from # to
// the end of the line. A text picture's pixels are numbers (a PBM's are 0 and 1, which need nothing between them); a binary one's come
// after one white space character: a PBM's eight to a byte, a row starting a new byte, and a PGM's or a PPM's one byte a sample, or two (the
// high byte first) when the largest value is more than 255. In a PBM 1 is black. Only the first picture of a file is read.

// The most pixels a picture may have: about the most a 10 MiB file of these formats can hold (a PBM's in bytes holds 80 million), for the
// memory the webview takes to draw it (four bytes a pixel).
export const NETPBM_MAX_PIXELS = 40_000_000;

const FORMATS = { 1: 'PBM', 2: 'PGM', 3: 'PPM', 4: 'PBM', 5: 'PGM', 6: 'PPM' };
const isSpace = byte => byte === 0x20 || byte === 0x09 || byte === 0x0a || byte === 0x0d || byte === 0x0b || byte === 0x0c;
const isDigit = byte => byte >= 0x30 && byte <= 0x39;

// Whether the bytes start as a Netpbm picture does: P1 to P6, then white space or a comment.
export function looksLikeNetpbm(bytes) {
  const b = bytes ?? [];
  return b[0] === 0x50 && b[1] >= 0x31 && b[1] <= 0x36 && (isSpace(b[2]) || b[2] === 0x23);
}

// The name of the format, as the student reads it: "PPM (P6)".
export function netpbmFormat(bytes) {
  const number = (bytes ?? [])[1] - 0x30;
  return FORMATS[number] ? `${FORMATS[number]} (P${number})` : '';
}

// A picture that cannot be read, with the reason in words the student can act on.
export class NetpbmError extends Error {}
const fail = text => { throw new NetpbmError(text); };
const ENDS = 'the file ends before its last pixel';

// Reads the bytes of a PBM, PGM or PPM picture:
//   { kind, width, height, maxval, format, data }
// kind is 'bitmap' (data: one byte a pixel, 1 for black), 'gray' (one byte a pixel, 0 to 255) or 'color' (three, red, green and blue),
// each sample scaled from 0..maxval to 0..255. Throws a NetpbmError when the bytes are not such a picture, or not all of one.
export function decodeNetpbm(bytes) {
  if (!looksLikeNetpbm(bytes)) fail('it is not a PBM, PGM or PPM picture');
  const number = bytes[1] - 0x30;
  const text = number <= 3;
  const kind = number % 3 === 1 ? 'bitmap' : number % 3 === 2 ? 'gray' : 'color';
  let at = 2;

  // White space and comments, then a number in decimal.
  const skip = () => {
    while (at < bytes.length) {
      if (isSpace(bytes[at])) at += 1;
      else if (bytes[at] === 0x23) { while (at < bytes.length && bytes[at] !== 0x0a && bytes[at] !== 0x0d) at += 1; }
      else break;
    }
  };
  const number10 = what => {
    skip();
    if (at >= bytes.length) fail(what === 'a pixel' ? ENDS : `the file ends before its ${what}`);
    const its = what === 'a pixel' ? what : `its ${what}`;
    if (!isDigit(bytes[at])) fail(`${its} is not a number`);
    let value = 0;
    while (at < bytes.length && isDigit(bytes[at])) {
      value = value * 10 + (bytes[at] - 0x30);
      if (value > 0xffffffff) fail(`${its} is too large`);
      at += 1;
    }
    return value;
  };

  const width = number10('width');
  const height = number10('height');
  const maxval = kind === 'bitmap' ? 1 : number10('largest value');
  if (width < 1 || height < 1) fail('its width and height must be at least 1');
  if (width * height > NETPBM_MAX_PIXELS) fail(`it has more than ${NETPBM_MAX_PIXELS / 1_000_000} million pixels`);
  if (maxval < 1 || maxval > 65535) fail('its largest value must be between 1 and 65535');
  const samples = kind === 'color' ? 3 : 1;
  const count = width * height * samples;
  const data = new Uint8Array(count);
  const scale = value => (maxval === 255 ? value : Math.round((value * 255) / maxval));
  const tooLarge = () => fail(`a value is larger than its largest value, ${maxval}`);

  if (text) {
    for (let i = 0; i < count; i += 1) {
      if (kind === 'bitmap') {
        // A PBM's pixels are 0 and 1, with or without white space between them.
        skip();
        if (at >= bytes.length) fail(ENDS);
        if (bytes[at] !== 0x30 && bytes[at] !== 0x31) fail('a pixel of a PBM is not 0 or 1');
        data[i] = bytes[at] - 0x30;
        at += 1;
      } else {
        const value = number10('a pixel');
        if (value > maxval) tooLarge();
        data[i] = scale(value);
      }
    }
    return { kind, width, height, maxval, format: netpbmFormat(bytes), data };
  }

  // One white space character ends the header of a binary picture; its pixels start after it.
  if (at >= bytes.length) fail(ENDS);
  if (!isSpace(bytes[at])) fail('its header does not end in white space');
  at += 1;
  if (kind === 'bitmap') {
    const row = Math.ceil(width / 8);
    if (bytes.length - at < row * height) fail(ENDS);
    for (let y = 0; y < height; y += 1) {
      for (let x = 0; x < width; x += 1) data[y * width + x] = (bytes[at + y * row + (x >> 3)] >> (7 - (x & 7))) & 1;
    }
  } else if (maxval < 256) {
    if (bytes.length - at < count) fail(ENDS);
    for (let i = 0; i < count; i += 1) {
      const value = bytes[at + i];
      if (value > maxval) tooLarge();
      data[i] = scale(value);
    }
  } else {
    if (bytes.length - at < count * 2) fail(ENDS);
    for (let i = 0; i < count; i += 1) {
      const value = (bytes[at + 2 * i] << 8) | bytes[at + 2 * i + 1];
      if (value > maxval) tooLarge();
      data[i] = scale(value);
    }
  }
  return { kind, width, height, maxval, format: netpbmFormat(bytes), data };
}

// The picture as a BMP file: one bit a pixel for a bitmap (white and black), eight for gray (with a palette of the 256 grays), 24 for
// color. Its rows are stored from the bottom up, each padded to four bytes, as BMP has them.
export function bmpOf({ kind, width, height, data }) {
  const bits = kind === 'bitmap' ? 1 : kind === 'gray' ? 8 : 24;
  const paletteSize = kind === 'bitmap' ? 2 : kind === 'gray' ? 256 : 0;
  const row = Math.ceil((width * bits) / 32) * 4;
  const offset = 14 + 40 + paletteSize * 4;
  const size = offset + row * height;
  const out = new Uint8Array(size);
  const view = new DataView(out.buffer);
  out[0] = 0x42; out[1] = 0x4d; // BM
  view.setUint32(2, size, true);
  view.setUint32(10, offset, true);
  view.setUint32(14, 40, true);
  view.setInt32(18, width, true);
  view.setInt32(22, height, true); // positive: the rows from the bottom up
  view.setUint16(26, 1, true);
  view.setUint16(28, bits, true);
  view.setUint32(30, 0, true); // no compression
  view.setUint32(34, row * height, true);
  view.setInt32(38, 2835, true); // 72 dots an inch
  view.setInt32(42, 2835, true);
  view.setUint32(46, paletteSize, true);
  if (kind === 'bitmap') {
    out.set([255, 255, 255, 0, 0, 0, 0, 0], 54); // 0 is white, 1 black, as in a PBM
  } else if (kind === 'gray') {
    for (let gray = 0; gray < 256; gray += 1) out.set([gray, gray, gray, 0], 54 + gray * 4);
  }
  for (let y = 0; y < height; y += 1) {
    const at = offset + (height - 1 - y) * row;
    const from = y * width;
    if (kind === 'bitmap') {
      for (let x = 0; x < width; x += 1) if (data[from + x]) out[at + (x >> 3)] |= 0x80 >> (x & 7);
    } else if (kind === 'gray') {
      out.set(data.subarray(from, from + width), at);
    } else {
      for (let x = 0; x < width; x += 1) {
        const pixel = (from + x) * 3;
        out[at + x * 3] = data[pixel + 2];
        out[at + x * 3 + 1] = data[pixel + 1];
        out[at + x * 3 + 2] = data[pixel];
      }
    }
  }
  return out;
}
