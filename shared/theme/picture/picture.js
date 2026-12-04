// A picture in a student's workspace, as the student's IDE and the proctor's review show it (docs/workspace/student-ide.md, "Editor" and
// "Pictures"; docs/workspace/proctor-view.md, "Files"). The rules here are pure, for the tests: which files are SVG pictures, how one
// becomes the address of an image, the steps of the zoom, and the pixel inspector's.
//
// The picture is drawn by an <img> from a data: address, never put into the page: the file is written by the student's own container,
// and an image runs no script and loads nothing from elsewhere. The pages' Content-Security-Policy allows data: images and no blob: ones.

// A file whose name ends in .svg, in any case. Not .svgz, which is compressed and so not text.
export const isSvgPath = path => /\.svg$/i.test(String(path ?? ''));

// Whether the text starts as an SVG does: after a byte order mark, white space, the XML declaration and other processing instructions, a
// DOCTYPE and comments, the first element is <svg. A file that only mentions <svg further on (an HTML page, a text about SVG) is not one.
export function looksLikeSvg(text) {
  const source = String(text ?? '');
  let at = source.charCodeAt(0) === 0xfeff ? 1 : 0;
  const skipSpace = () => { while (at < source.length && /\s/.test(source[at])) at += 1; };
  const skipPast = end => { const found = source.indexOf(end, at); at = found < 0 ? source.length : found + end.length; return found >= 0; };
  for (;;) {
    skipSpace();
    if (source.startsWith('<?', at)) { if (!skipPast('?>')) return false; continue; }
    if (source.startsWith('<!--', at)) { if (!skipPast('-->')) return false; continue; }
    if (source.slice(at, at + 9).toUpperCase() === '<!DOCTYPE') {
      // A DOCTYPE may carry declarations of its own between [ and ], which may hold a >.
      const close = source.indexOf('>', at);
      const open = source.indexOf('[', at);
      if (open >= 0 && (close < 0 || open < close)) { at = open; if (!skipPast(']')) return false; }
      if (!skipPast('>')) return false;
      continue;
    }
    break;
  }
  return /^<svg[\s>/]/.test(source.slice(at, at + 5));
}

// The address of the picture: the text, percent-encoded, so that a # (which would end the address), a % and letters such as the ó of
// "Autómata" reach the image as they are. A lone half of a surrogate pair (which encodeURIComponent refuses) becomes U+FFFD. (No
// look-behind in the pattern: an older webview cannot even read a script that has one.)
export function svgDataUri(text) {
  const whole = String(text ?? '').replace(/[\uD800-\uDBFF][\uDC00-\uDFFF]|[\uD800-\uDFFF]/g, unit => (unit.length === 2 ? unit : '\uFFFD'));
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(whole)}`;
}

// The zoom: Fit (the picture as large as the room allows, never larger than its own size), or one of these steps of its own size. A
// picture of pixels (a PNG, a PPM: not an SVG) goes on to 3200 %, where a pixel is a square the mouse can point at, and is drawn with
// sharp pixels past 400 % (SHARP_PAST), each pixel one colour from edge to edge, not blurred into its neighbours, or whenever it is
// enlarged when the student chooses Sharp pixels (sharpAt).
export const FIT = 'fit';
export const PICTURE_ZOOMS = [0.5, 0.75, 1, 1.5, 2, 3, 4];
export const PIXEL_ZOOMS = [...PICTURE_ZOOMS, 6, 8, 12, 16, 24, 32];
export const SHARP_PAST = 4;

// Whether a picture of pixels drawn at `scale` has sharp pixels: past 400 % always, and whenever it is enlarged (past 100 %) when the
// student chose Sharp pixels (`always`). Drawn smaller than its own size it is smoothed either way: several of its pixels share one of
// the screen's there, and drawing one of them would hide the others.
export const sharpAt = (scale, always = false) => scale > (always ? 1 : SHARP_PAST);

// The scale a picture of width × height is drawn at to fit a room of roomWidth × roomHeight: down to fit it, never up past 1.
export function fitScale(width, height, roomWidth, roomHeight) {
  if (!(width > 0 && height > 0)) return 1;
  return Math.max(0.01, Math.min(1, Math.max(roomWidth, 1) / width, Math.max(roomHeight, 1) / height));
}

// The zoom after a step of delta from the current one, where scale is what the current one draws at (Fit draws at fitScale): + is the
// next step larger than that, − the next smaller, 0 is Fit. At either end of the steps the zoom stays as it is.
export function stepPictureZoom(zoom, scale, delta, steps = PICTURE_ZOOMS) {
  if (delta === 0) return FIT;
  const near = 0.001;
  const next = delta > 0 ? steps.find(step => step > scale + near) : [...steps].reverse().find(step => step < scale - near);
  return next ?? zoom;
}

// The zoom as the student reads it: "37 %".
export const zoomLabel = scale => `${Math.round(scale * 100)} %`;

// ----- the pixel inspector ---------------------------------------------------------------------------------------------------------

// The pixel at a point of the picture as drawn: (left, top) from its top left corner, in a drawing of drawnWidth × drawnHeight of a
// picture of width × height pixels. x is the column and y the row, from 0 at the top left, as a program reads them (img[y, x] in
// NumPy and OpenCV). A point on the last edge, or just past it, is the last pixel.
export function pixelAt(left, top, drawnWidth, drawnHeight, width, height) {
  if (!(width > 0 && height > 0 && drawnWidth > 0 && drawnHeight > 0)) return null;
  const clamp = (value, size) => Math.min(size - 1, Math.max(0, Math.floor(value)));
  return { x: clamp((left * width) / drawnWidth, width), y: clamp((top * height) / drawnHeight, height) };
}

// A pixel moved by (dx, dy), kept in the picture.
export function movePixel({ x, y }, dx, dy, width, height) {
  return { x: Math.min(width - 1, Math.max(0, x + dx)), y: Math.min(height - 1, Math.max(0, y + dy)) };
}

const hex2 = value => value.toString(16).padStart(2, '0').toUpperCase();
// The value of a pixel as the student reads it: red, green and blue from 0 to 255, its hex form (# and six digits, upper case), and its
// alpha when it is not opaque.
//   { rgb: 'R 255 · G 128 · B 0', hex, alpha: '' or 'A 128', spoken: 'red 255, green 128, blue 0' }
export function pixelText({ r, g, b, a = 255 }) {
  return {
    rgb: `R ${r} · G ${g} · B ${b}`,
    hex: `#${hex2(r)}${hex2(g)}${hex2(b)}`,
    alpha: a < 255 ? `A ${a}` : '',
    spoken: `red ${r}, green ${g}, blue ${b}${a < 255 ? `, alpha ${a}` : ''}`,
  };
}
