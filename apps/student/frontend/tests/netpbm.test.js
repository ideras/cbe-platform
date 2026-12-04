import { test } from 'node:test';
import assert from 'node:assert/strict';
import { looksLikeNetpbm, netpbmFormat, decodeNetpbm, bmpOf, NetpbmError, NETPBM_MAX_PIXELS } from '../../../../shared/theme/picture/netpbm.js';

const bytes = (...parts) => new Uint8Array(parts.flatMap(part => (typeof part === 'string' ? [...Buffer.from(part, 'latin1')] : part)));

// A BMP read back by rules of its own, not the writer's: its headers, its palette, its rows from the bottom up, each padded to four bytes.
function readBmp(file) {
  const view = new DataView(file.buffer, file.byteOffset, file.byteLength);
  assert.equal(String.fromCharCode(file[0], file[1]), 'BM');
  assert.equal(view.getUint32(2, true), file.length, 'the file size in the header');
  assert.equal(view.getUint32(14, true), 40, 'a BITMAPINFOHEADER');
  assert.equal(view.getUint32(30, true), 0, 'no compression');
  const offset = view.getUint32(10, true);
  const width = view.getInt32(18, true);
  const height = view.getInt32(22, true);
  const bits = view.getUint16(28, true);
  const colors = view.getUint32(46, true);
  const palette = Array.from({ length: colors }, (_, i) => [file[56 + i * 4], file[55 + i * 4], file[54 + i * 4]]);
  const row = Math.ceil((width * bits) / 32) * 4;
  assert.equal(file.length, offset + row * height, 'the rows, padded');
  const pixel = (x, y) => {
    const at = offset + (height - 1 - y) * row;
    if (bits === 1) return palette[(file[at + (x >> 3)] >> (7 - (x & 7))) & 1];
    if (bits === 8) return palette[file[at + x]];
    return [file[at + x * 3 + 2], file[at + x * 3 + 1], file[at + x * 3]];
  };
  return { width, height, bits, pixel };
}
const rgbOf = picture => {
  const { width, height, kind, data } = picture;
  return Array.from({ length: width * height }, (_, i) => (kind === 'color' ? [data[i * 3], data[i * 3 + 1], data[i * 3 + 2]]
    : kind === 'gray' ? [data[i], data[i], data[i]] : data[i] ? [0, 0, 0] : [255, 255, 255]));
};
const bmpRgb = picture => { const bmp = readBmp(bmpOf(picture)); return Array.from({ length: bmp.width * bmp.height }, (_, i) => bmp.pixel(i % bmp.width, Math.floor(i / bmp.width))); };

test('a netpbm picture is known by its magic number, P1 to P6, and white space or a comment after it', () => {
  for (const head of ['P1 ', 'P2\n', 'P3\t', 'P4\r\n', 'P5#made by hand\n', 'P6 ']) assert.ok(looksLikeNetpbm(bytes(head)), head);
  for (const head of ['P7 ', 'P0 ', 'P6x', 'P', 'p6 ', '', 'PNG']) assert.ok(!looksLikeNetpbm(bytes(head)), head);
  assert.equal(netpbmFormat(bytes('P1 ')), 'PBM (P1)');
  assert.equal(netpbmFormat(bytes('P5 ')), 'PGM (P5)');
  assert.equal(netpbmFormat(bytes('P6 ')), 'PPM (P6)');
});

test('a PBM as text: 1 is black, digits may touch, comments anywhere in it', () => {
  const picture = decodeNetpbm(bytes('P1\n# a cross\n3 2\n010\n1 1 1\n'));
  assert.deepEqual({ ...picture, data: [...picture.data] }, { kind: 'bitmap', width: 3, height: 2, maxval: 1, format: 'PBM (P1)', data: [0, 1, 0, 1, 1, 1] });
  assert.deepEqual([...decodeNetpbm(bytes('P1 2 2 1#c\n0 0 1')).data], [1, 0, 0, 1]);
});

test('a PGM and a PPM as text, their samples scaled to 0..255', () => {
  const gray = decodeNetpbm(bytes('P2\n2 2\n15\n0 15\n7 8\n'));
  assert.deepEqual([...gray.data], [0, 255, 119, 136]);
  assert.equal(gray.kind, 'gray');
  const color = decodeNetpbm(bytes('P3 2 1 255\n255 0 0  0 128 255\n'));
  assert.deepEqual([...color.data], [255, 0, 0, 0, 128, 255]);
  assert.equal(color.kind, 'color');
  assert.equal(color.format, 'PPM (P3)');
});

test('a PBM in bytes: eight pixels a byte, each row starting a new byte', () => {
  // 10 pixels wide: two bytes a row, the last six bits of each row unused.
  const picture = decodeNetpbm(bytes('P4\n10 2\n', [0b10000000, 0b01000000, 0b11111111, 0b11000000]));
  assert.deepEqual([...picture.data], [1, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1]);
});

test('a PGM and a PPM in bytes: one byte a sample, or two with the high byte first', () => {
  assert.deepEqual([...decodeNetpbm(bytes('P5 3 1 255\n', [0, 128, 255])).data], [0, 128, 255]);
  // Bytes that look like white space or a comment are pixels once the header has ended.
  assert.deepEqual([...decodeNetpbm(bytes('P5 2 1 255 ', [0x23, 0x0a])).data], [0x23, 0x0a]);
  assert.deepEqual([...decodeNetpbm(bytes('P5 2 1 65535\n', [0xff, 0xff, 0x80, 0x00])).data], [255, 128]);
  assert.deepEqual([...decodeNetpbm(bytes('P5 2 1 1023\n', [0x03, 0xff, 0x02, 0x00])).data], [255, 128]);
  assert.deepEqual([...decodeNetpbm(bytes('P6\n# from cv2\n2 1\n255\n', [255, 0, 0, 1, 2, 3])).data], [255, 0, 0, 1, 2, 3]);
});

test('a picture that is not one, or not all of one, says why', () => {
  const why = source => { try { decodeNetpbm(source); return ''; } catch (error) { assert.ok(error instanceof NetpbmError, String(error)); return error.message; } };
  assert.match(why(bytes('P6\n4 4\n255\n', [1, 2, 3])), /ends before its last pixel/, 'a P6 still being written');
  assert.match(why(bytes('P3 2 1 255\n1 2 3 4')), /ends before its last pixel/);
  assert.match(why(bytes('P4 9 2\n', [0, 0, 0])), /ends before its last pixel/);
  assert.match(why(bytes('P6 2 2')), /ends before its largest value/);
  assert.match(why(bytes('P6 2')), /ends before its height/);
  assert.match(why(bytes('P5 2 1 100\n', [50, 101])), /larger than its largest value, 100/);
  assert.match(why(bytes('P2 1 1 9\n10')), /larger than its largest value, 9/);
  assert.match(why(bytes('P5 1 1 0\n', [0])), /between 1 and 65535/);
  assert.match(why(bytes('P5 1 1 65536\n', [0, 0])), /between 1 and 65535/);
  assert.match(why(bytes('P1 0 3\n')), /at least 1/);
  assert.match(why(bytes(`P4 ${NETPBM_MAX_PIXELS + 1} 1\n`)), /more than 40 million pixels/);
  assert.match(why(bytes('P2 a 1 255 0')), /width is not a number/);
  assert.match(why(bytes('P2 1 1 255 x')), /a pixel is not a number/);
  assert.match(why(bytes('P1 2 1 0 2')), /not 0 or 1/);
  assert.match(why(bytes('P6 1 1 255x', [1, 2, 3])), /does not end in white space/);
  assert.match(why(bytes('PNG')), /not a PBM, PGM or PPM/);
});

test('the BMP a picture becomes has the same pixels, in each of its three kinds', () => {
  const pictures = [
    decodeNetpbm(bytes('P1 10 3\n1010101010 0101010101 1111100000')),
    decodeNetpbm(bytes('P5 5 2 255\n', [0, 50, 100, 150, 200, 1, 2, 3, 4, 255])),
    decodeNetpbm(bytes('P6 3 2 255\n', [255, 0, 0, 0, 255, 0, 0, 0, 255, 10, 20, 30, 40, 50, 60, 70, 80, 90])),
    decodeNetpbm(bytes('P6 1 1 255\n', [9, 8, 7])),
  ];
  for (const picture of pictures) {
    const bmp = readBmp(bmpOf(picture));
    assert.equal(bmp.width, picture.width);
    assert.equal(bmp.height, picture.height);
    assert.equal(bmp.bits, { bitmap: 1, gray: 8, color: 24 }[picture.kind]);
    assert.deepEqual(bmpRgb(picture), rgbOf(picture), picture.format);
  }
});
