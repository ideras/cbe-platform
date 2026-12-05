import { test, expect } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// A picture that is not text opens from the file tree as its picture (docs/workspace/student-ide.md, "Pictures"): what a program of an
// image-processing course saves (cv2.imwrite, plt.savefig), read from the in-memory container in pieces, as tests/ui/workspace.spec.js.

// Pictures made by Pillow: PNG 40 × 20 and 80 × 20, JPEG 30 × 24, a GIF of two frames 16 × 12, WebP 24 × 18, BMP 3 × 2, ICO 32 × 32.
const PNG = 'iVBORw0KGgoAAAANSUhEUgAAACgAAAAUCAIAAABwJOjsAAAAJ0lEQVR4nGM8ISfHMBCAaUBsHbV41OJRi0ctHrV41OJRi0ctHhAAAF+MASwoT9QRAAAAAElFTkSuQmCC';
const PNG_WIDE = 'iVBORw0KGgoAAAANSUhEUgAAAFAAAAAUCAIAAACVui2AAAAAOElEQVR4nO3PAREAIAjAQCAIOYlILFvo3dwn2LJn4yf1OuA2h+kcpnOYzmE6h+kcpnOYzmE6h+kOR2sBhj+OG84AAAAASUVORK5CYII=';
const JPEG = '/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAMCAgMCAgMDAwMEAwMEBQgFBQQEBQoHBwYIDAoMDAsKCwsNDhIQDQ4RDgsLEBYQERMUFRUVDA8XGBYUGBIUFRT/2wBDAQMEBAUEBQkFBQkUDQsNFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBT/wAARCAAYAB4DASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwDh6KKK/Oj+WgooooAKKKKACiiigD//2Q==';
const GIF = 'R0lGODlhEAAMAIEAAP8AAAAAAAAAAAAAACH/C05FVFNDQVBFMi4wAwEAAAAh+QQAFAAAACwAAAAAEAAMAAAIGQABCBxIsKDBgwgTKlzIsKHDhxAjSpwoMCAAIfkEARQAAQAsAAAAABAADACBAAD/AAAAAAAAAAAACBkAAQgcSLCgwYMIEypcyLChw4cQI0qcKDAgADs=';
const WEBP = 'UklGRhwAAABXRUJQVlA4TBAAAAAvF0AEAAdQ5OpH/wMR0f8A';
const BMP = 'Qk1OAAAAAAAAADYAAAAoAAAAAwAAAAIAAAABABgAAAAAABgAAADEDgAAxA4AAAAAAAAAAAAAHhQKPDIoWlBGAAAAAAD/AP8A/wAAAAAA';
const ICO = 'AAABAAEAICAAAAAAIABqAAAAFgAAAIlQTkcNChoKAAAADUlIRFIAAAAgAAAAIAgGAAAAc3p69AAAADFJREFUeJztzkEBACAQgDA0tXFsqjHuMwqwdbqvwfbkHAAAAAAAAAAAAAAAAAAAoOoDwrkCVzEnodEAAAAASUVORK5CYII=';
const b64 = bytes => Buffer.from(bytes).toString('base64');
const head = text => [...Buffer.from(text, 'latin1')];
// Netpbm pictures as a C program writes them: a PPM in bytes, a PGM of 16 bits, a PBM 10 pixels wide, and a PPM as text.
const P6 = b64([...head('P6\n# hecho a mano\n2 1\n255\n'), 255, 0, 0, 0, 0, 255]);
const P5 = b64([...head('P5 2 1 65535\n'), 0xff, 0xff, 0x80, 0x00]);
const P4 = b64([...head('P4\n10 2\n'), 0b10000000, 0b01000000, 0xff, 0xc0]);
const P3 = 'P3\n2 1\n255\n255 0 0  0 0 255\n';
// A PNG of 3 × 2 pixels with an alpha channel, written by hand (zlib): red, green, blue; #0C2238, white at alpha 128, nothing at all. Then
// the same saved again with its third pixel #C86432.
const DOTS = 'iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAYAAACddGYaAAAAHElEQVR42mP4z8DwHwwZ/v9n4FGy+A8EDQxAAACWQArdqg7rjwAAAABJRU5ErkJggg==';
const DOTS_AGAIN = 'iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAYAAACddGYaAAAAHUlEQVR42mP4z8DwHwRPpBj9Z+BRsvgPBA0MQAAAncULPItHyewAAAAASUVORK5CYII=';
const MiB = 1 << 20;

const project = {
  'Makefile': 'all:\n\techo build\n',
  'notes.txt': 'first line\nsecond line\n',
  'entrada.png': { base64: PNG },
  'salida.png': { base64: PNG },
  'foto.jpg': { base64: JPEG },
  'anim.gif': { base64: GIF },
  'cuadro.webp': { base64: WEBP },
  'tabla.bmp': { base64: BMP },
  'favicon.ico': { base64: ICO },
  'lena.ppm': { base64: P6 },
  'gris.pgm': { base64: P5 },
  'bits.pbm': { base64: P4 },
  'texto.ppm': P3,
  'notas.png': 'Just notes, saved under the wrong name.\n',
  'puntos.png': { base64: DOTS },
};

async function start(page, options = {}, viewport = { width: 1280, height: 800 }) {
  await page.setViewportSize(viewport);
  const problems = [];
  page.on('pageerror', error => problems.push(`pageerror: ${error.message}`));
  page.on('console', message => { if (message.type() === 'error') problems.push(`console: ${message.text()}`); });
  await page.addInitScript(() => {
    window.__storage = [];
    for (const method of ['setItem', 'removeItem', 'clear']) {
      const original = Storage.prototype[method];
      Storage.prototype[method] = function (...args) { window.__storage.push(method); return original.apply(this, args); };
    }
  });
  await page.goto('/');
  await page.evaluate(value => window.__studentHarness.useWorkspace(value), { files: project, instructions: '', ...options });
  await page.getByLabel('I have read these rules').check();
  await page.getByLabel('Account number').fill('00123');
  await page.getByLabel('Exam PIN').fill('synthetic PIN');
  await page.getByRole('button', { name: 'Login / resume' }).click();
  await expect(page.getByRole('tree', { name: 'Project files' })).toBeVisible();
  await expect(page.getByRole('treeitem', { name: 'Makefile' })).toBeVisible();
  return problems;
}
const server = (page, expression, arg) => page.evaluate(([code, value]) => new Function('server', 'value', `return ${code}`)(window.__studentHarness.workspaceServer, value), [expression, arg]);
// A program writes a file: its bytes, given as base64.
const save = (page, path, base64) => server(page, 'server.externalWrite(value[0], Uint8Array.from(atob(value[1]), c => c.charCodeAt(0)))', [path, base64]);
// A program writes a large PNG: the small one, then `extra` bytes after its end, which a decoder does not read.
const saveLarge = (page, path, extra) => server(page, `server.externalWrite(value[0], (() => { const png = Uint8Array.from(atob(value[1]), c => c.charCodeAt(0));
  const bytes = new Uint8Array(png.length + value[2]); bytes.set(png); return bytes; })())`, [path, PNG, extra]);
const reads = (page, path) => server(page, 'server.requests.filter(r => r.path === value).map(r => [r.type, r.offset ?? null])', path);
const open = (page, name) => page.getByRole('treeitem', { name, exact: true }).click();
const pictureOf = (page, name) => page.getByRole('img', { name: `Picture in ${name}` });
const regionOf = (page, name) => page.getByRole('region', { name: `Picture of ${name}` });
const zoomGroup = page => page.getByRole('group', { name: 'Picture zoom' });
const viewButton = (page, name) => page.getByRole('button', { name, exact: true });
const tabOf = (page, name) => page.getByRole('tab', { name: new RegExp(`^${name.replace('.', '\\.')}`) });
// The picture's pixels as the webview decoded them, red, green, blue and alpha, row by row.
const pixelsOf = image => image.evaluate(img => {
  const canvas = document.createElement('canvas');
  canvas.width = img.naturalWidth; canvas.height = img.naturalHeight;
  const context = canvas.getContext('2d');
  context.drawImage(img, 0, 0);
  return [...context.getImageData(0, 0, canvas.width, canvas.height).data];
});
const drawn = image => image.evaluate(img => img.complete && img.naturalWidth > 0 ? [img.naturalWidth, img.naturalHeight] : null);

test('a PNG opens from the file tree as its picture: what it is, its zoom, and nothing of the editor', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'salida.png');
  const picture = pictureOf(page, 'salida.png');
  await expect(picture).toBeVisible();
  expect(await drawn(picture)).toEqual([40, 20]);
  expect(await picture.getAttribute('src')).toMatch(/^data:image\/png;base64,iVBOR/);
  expect(await picture.getAttribute('draggable')).toBe('false');
  await expect(regionOf(page, 'salida.png')).toBeFocused();
  await expect(zoomGroup(page)).toContainText('PNG · 96 bytes · 40 × 20 px');
  await expect(zoomGroup(page)).toContainText('100 %');
  // No source to show, no code text to size, no editor.
  await expect(page.getByRole('group', { name: 'Show salida.png as' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: /Larger code text/ })).toHaveCount(0);
  await expect(page.getByRole('textbox', { name: 'Editor for salida.png' })).toHaveCount(0);
  await page.keyboard.press('+');
  await expect(zoomGroup(page)).toContainText('150 %');
  await page.keyboard.press('0');
  await expect(zoomGroup(page)).toContainText('100 %');
  // Read as bytes, in one piece; never as text.
  expect(await reads(page, 'salida.png')).toEqual([['fs.read_bytes', 0]]);
  expect(await server(page, 'server.requests.find(r => r.path === "salida.png").length')).toBe(MiB);
  expect(problems).toEqual([]);
});

test('each kind of picture is drawn: the ones the webview draws, and PBM, PGM and PPM with their exact pixels', async ({ page }) => {
  const problems = await start(page);
  // A GIF is drawn from its own bytes, so it plays. The netpbm pictures are drawn with the values the file holds: red and blue; white
  // and the 16-bit half gray; black, then white.
  const kinds = [
    ['foto.jpg', 'JPEG', 30, 24], ['anim.gif', 'GIF', 16, 12, { src: /^data:image\/gif;base64,R0lGOD/ }], ['cuadro.webp', 'WebP', 24, 18],
    ['tabla.bmp', 'BMP', 3, 2, { first: [255, 0, 0, 255] }], ['favicon.ico', 'ICO', 32, 32],
    ['lena.ppm', 'PPM (P6)', 2, 1, { pixels: [255, 0, 0, 255, 0, 0, 255, 255] }],
    ['gris.pgm', 'PGM (P5)', 2, 1, { pixels: [255, 255, 255, 255, 128, 128, 128, 255] }],
    ['bits.pbm', 'PBM (P4)', 10, 2, { first: [0, 0, 0, 255, 255, 255, 255, 255] }],
  ];
  for (const [name, format, width, height, check = {}] of kinds) {
    await open(page, name);
    const picture = pictureOf(page, name);
    await expect(picture, name).toBeVisible();
    await expect.poll(() => drawn(picture), name).toEqual([width, height]);
    await expect(zoomGroup(page), name).toContainText(`${format} · `);
    await expect(zoomGroup(page), name).toContainText(`${width} × ${height} px`);
    if (check.src) expect(await picture.getAttribute('src'), name).toMatch(check.src);
    if (check.pixels) expect(await pixelsOf(picture), name).toEqual(check.pixels);
    if (check.first) expect((await pixelsOf(picture)).slice(0, check.first.length), name).toEqual(check.first);
  }
  expect(problems).toEqual([]);
});

test('a PPM written as text is its picture, with its text a click away, and the text being edited is what is drawn', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'texto.ppm');
  const picture = page.getByRole('img', { name: 'Picture drawn by texto.ppm' });
  await expect(picture).toBeVisible();
  expect(await pixelsOf(picture)).toEqual([255, 0, 0, 255, 0, 0, 255, 255]);
  await expect(zoomGroup(page)).toContainText('PPM (P3) · 28 bytes · 2 × 1 px');
  await expect(page.getByRole('group', { name: 'Show texto.ppm as' })).toBeVisible();
  await viewButton(page, 'Source').click();
  const editor = page.getByRole('textbox', { name: 'Editor for texto.ppm' });
  await expect(editor).toBeFocused();
  await expect(editor).toContainText('255 0 0  0 0 255');
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.type('P3\n1 1\n255\n0 255 0\n');
  await viewButton(page, 'Picture').click();
  await expect.poll(() => pixelsOf(picture)).toEqual([0, 255, 0, 255]);
  await expect.poll(() => server(page, 'server.files.get("texto.ppm")')).toBe('P3\n1 1\n255\n0 255 0\n');
  expect(problems).toEqual([]);
});

test('a picture a program saves again is drawn again at its zoom; one half written waits for the next change; one deleted stays, said so', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'salida.png');
  const picture = pictureOf(page, 'salida.png');
  await expect(picture).toBeVisible();
  await zoomGroup(page).getByRole('button', { name: '+ Zoom in' }).click();
  await zoomGroup(page).getByRole('button', { name: '+ Zoom in' }).click();
  await expect(zoomGroup(page)).toContainText('200 %');
  await save(page, 'salida.png', PNG_WIDE);
  await expect(zoomGroup(page)).toContainText('80 × 20 px');
  await expect.poll(() => drawn(picture)).toEqual([80, 20]);
  await expect(zoomGroup(page)).toContainText('200 %');
  // cv2.imwrite caught in the middle: a short notice, not an error, until the file changes again.
  await save(page, 'salida.png', b64([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 73, 72]));
  await expect(page.getByText('This file cannot be drawn as a picture yet.')).toBeVisible();
  await expect(page.getByText('If a program is writing it, it is drawn when the file changes again.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Show the source' })).toHaveCount(0);
  await save(page, 'salida.png', PNG);
  await expect.poll(() => drawn(picture)).toEqual([40, 20]);
  await expect(zoomGroup(page)).toContainText('200 %');
  await server(page, 'server.externalDelete("salida.png")');
  await expect(page.getByText('This file no longer exists. The picture is the last one read.')).toBeVisible();
  await expect(picture).toBeVisible();
  expect(problems).toEqual([]);
});

test('a large picture comes in pieces and says how much of it has come; one over 10 MiB is not read', async ({ page }) => {
  const problems = await start(page);
  await saveLarge(page, 'grande.png', 3.5 * MiB);
  await server(page, 'server.pieceDelay = 300');
  await open(page, 'grande.png');
  const coming = page.getByRole('progressbar', { name: 'Reading grande.png' });
  await expect(coming).toBeVisible();
  await expect(page.getByText(/MB of 3\.7 MB/)).toBeVisible();
  const picture = pictureOf(page, 'grande.png');
  await expect(picture).toBeVisible({ timeout: 10_000 });
  await expect(coming).toHaveCount(0);
  await expect(zoomGroup(page)).toContainText('PNG · 3.7 MB · 40 × 20 px');
  expect(await reads(page, 'grande.png')).toEqual([0, 1, 2, 3].map(piece => ['fs.read_bytes', piece * MiB]));
  await server(page, 'server.pieceDelay = 0');

  await saveLarge(page, 'enorme.png', 10 * MiB);
  await open(page, 'enorme.png');
  await expect(page.getByText('This picture is larger than 10 MiB, so it is not shown here.')).toBeVisible();
  expect(await reads(page, 'enorme.png')).toEqual([['fs.read_bytes', 0]]);
  expect(problems).toEqual([]);
});

test('a picture beside the one it was made from; a tab that comes back is not read again and keeps its zoom, in either pane', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'entrada.png');
  await page.getByRole('treeitem', { name: 'salida.png', exact: true }).click({ modifiers: ['Alt'] });
  const left = page.getByRole('region', { name: 'Editor (left)' });
  const right = page.getByRole('region', { name: 'Editor (right)' });
  await expect(left.getByRole('img', { name: 'Picture in entrada.png' })).toBeVisible();
  await expect(right.getByRole('img', { name: 'Picture in salida.png' })).toBeVisible();
  await right.getByRole('button', { name: '+ Zoom in' }).click();
  await expect(right.getByRole('group', { name: 'Picture zoom' })).toContainText('150 %');
  // Another file in front of it, then the picture again: drawn at once, from what was read.
  await open(page, 'notes.txt');
  await expect(right.getByRole('textbox', { name: 'Editor for notes.txt' })).toBeVisible();
  await tabOf(page, 'salida.png').click();
  await expect(right.getByRole('img', { name: 'Picture in salida.png' })).toBeVisible();
  await expect(right.getByRole('group', { name: 'Picture zoom' })).toContainText('150 %');
  // Moved to the other pane, it keeps its zoom too, and is still not read again.
  await page.getByRole('button', { name: 'Move to the other side (right)' }).click();
  await expect(left.getByRole('group', { name: 'Picture zoom' })).toContainText('150 %');
  expect(await reads(page, 'salida.png')).toEqual([['fs.read_bytes', 0]]);
  // What changed while it was behind is read when it comes to the front.
  await tabOf(page, 'entrada.png').click();
  await save(page, 'salida.png', PNG_WIDE);
  await expect.poll(() => reads(page, 'salida.png')).toEqual([['fs.read_bytes', 0]]);
  await tabOf(page, 'salida.png').click();
  await expect(left.getByRole('group', { name: 'Picture zoom' })).toContainText('80 × 20 px');
  expect(problems).toEqual([]);
});

test('a file that is not a picture, and a workspace too old to send pictures, say so in words', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'notas.png');
  await expect(page.getByText('This file cannot be shown as a picture: it is not a PNG, JPEG, GIF, WebP, BMP, ICO, PBM, PGM, PPM or SVG picture.')).toBeVisible();
  await server(page, 'server.oldAgent = true');
  await open(page, 'foto.jpg');
  await expect(page.getByText('This workspace cannot show pictures yet: it was set up before the IDE could. Ask your teacher to update it.')).toBeVisible();
  expect(problems).toEqual([]);
});

test('a Markdown document shows a PPM, a BMP and a picture larger than 1 MiB', async ({ page }) => {
  const problems = await start(page, { files: { ...project, 'README.md': '# Resultados\n\n![Entrada](lena.ppm)\n\n![Tabla](tabla.bmp)\n\n![Grande](grande.png)\n' } });
  await saveLarge(page, 'grande.png', 2 * MiB);
  await open(page, 'README.md');
  const doc = page.getByRole('region', { name: 'README.md (document)' });
  for (const [alt, size] of [['Entrada', [2, 1]], ['Tabla', [3, 2]], ['Grande', [40, 20]]]) {
    await expect.poll(() => drawn(doc.getByRole('img', { name: alt })), alt).toEqual(size);
  }
  expect(problems).toEqual([]);
});

// The pixel inspector's line under a picture of pixels, and what it says when the mouse is on no pixel and none is held.
const readout = page => page.locator('p.pixel');
const HINT = 'Point at a pixel to read its value. A click holds it; Shift and the arrow keys move it.';
const heldSaid = page => page.getByRole('status').filter({ hasText: /^Pixel x/ });
// The middle of pixel (x, y) of a picture on the screen.
async function pixelPoint(picture, x, y) {
  const box = await picture.boundingBox();
  const [width, height] = await drawn(picture);
  return { x: box.x + ((x + 0.5) * box.width) / width, y: box.y + ((y + 0.5) * box.height) / height };
}
const pointAt = async (page, picture, x, y) => { const at = await pixelPoint(picture, x, y); await page.mouse.move(at.x, at.y); };
const clickAt = async (page, picture, x, y) => { const at = await pixelPoint(picture, x, y); await page.mouse.click(at.x, at.y); };
// Press + until the zoom is `label`. After switching pictures, target the new region rather than relying on the focus handoff.
async function zoomTo(page, label, keys = page.keyboard) {
  for (let i = 0; i < 16 && !(await zoomGroup(page).textContent()).trim().endsWith(label); i += 1) await keys.press('+');
  await expect(zoomGroup(page)).toContainText(label);
}

test('the pixel inspector says the column, the row and the value of the pixel under the mouse; a click or the keys hold one', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'puntos.png');
  const picture = pictureOf(page, 'puntos.png');
  await expect.poll(() => drawn(picture)).toEqual([3, 2]);
  const line = readout(page);
  await expect(line).toHaveText(HINT);
  // A picture of pixels zooms on past 400 %, to 3200 %, where + can go no further.
  await zoomTo(page, '3200 %');
  await expect(zoomGroup(page).getByRole('button', { name: '+ Zoom in' })).toHaveAttribute('aria-disabled', 'true');
  expect(await picture.boundingBox()).toMatchObject({ width: 96, height: 64 });

  // x is the column and y the row, from 0 at the top left; the value is what the file holds, with its alpha when it is not opaque.
  await pointAt(page, picture, 0, 0);
  await expect(line).toContainText('x 0 · y 0');
  await expect(line).toContainText('R 255 · G 0 · B 0');
  await expect(line).toContainText('#FF0000');
  await expect(line).not.toContainText(/A \d/);
  await pointAt(page, picture, 0, 1);
  await expect(line).toContainText('x 0 · y 1');
  await expect(line).toContainText('R 12 · G 34 · B 56');
  await expect(line).toContainText('#0C2238');
  await pointAt(page, picture, 1, 1);
  await expect(line).toContainText('A 128');
  await pointAt(page, picture, 2, 1);
  await expect(line).toContainText('A 0');
  await pointAt(page, picture, 2, 0);
  await expect(line).toContainText('#0000FF');
  await expect(line.locator('.swatch')).toHaveCSS('background-color', 'rgb(0, 0, 255)');
  await page.mouse.move(5, 5);
  await expect(line).toHaveText(HINT);

  // A click holds a pixel: it is marked, its value stays while the mouse is elsewhere, and a screen reader is told it.
  await clickAt(page, picture, 2, 0);
  await expect(line).toContainText('Held · Esc lets it go');
  await page.mouse.move(5, 5);
  await expect(line).toContainText('x 2 · y 0');
  await expect(line).toContainText('#0000FF');
  await expect(heldSaid(page)).toHaveText('Pixel x 2, y 0: red 0, green 0, blue 255.');
  await expect(page.locator('.pixel-mark')).toBeVisible();
  // Shift and the arrow keys move it, and it stays in the picture.
  await expect(regionOf(page, 'puntos.png')).toBeFocused();
  await page.keyboard.press('Shift+ArrowDown');
  await expect(line).toContainText('x 2 · y 1');
  await page.keyboard.press('Shift+ArrowDown');
  await page.keyboard.press('Shift+ArrowRight');
  await expect(line).toContainText('x 2 · y 1');
  await page.keyboard.press('Shift+ArrowLeft');
  await expect(line).toContainText('x 1 · y 1');
  await expect(heldSaid(page)).toHaveText('Pixel x 1, y 1: red 255, green 255, blue 255, alpha 128.');
  // Escape lets it go; with nothing held, the keys start in the middle of what is in view.
  await page.keyboard.press('Escape');
  await expect(line).toHaveText(HINT);
  await expect(page.locator('.pixel-mark')).toHaveCount(0);
  await page.keyboard.press('Shift+ArrowRight');
  await expect(line).toContainText('x 1 · y 1');
  await expect(line).toContainText('Held');
  // A click on the held pixel lets it go.
  await clickAt(page, picture, 1, 1);
  await page.mouse.move(5, 5);
  await expect(line).toHaveText(HINT);

  // The picture saved again: the held pixel says its new value.
  await clickAt(page, picture, 2, 0);
  await page.mouse.move(5, 5);
  await save(page, 'puntos.png', DOTS_AGAIN);
  await expect(line).toContainText('#C86432');
  await expect(heldSaid(page)).toHaveText('Pixel x 2, y 0: red 200, green 100, blue 50.');

  // A PPM written as text has the inspector in its picture too; the tab that comes back keeps its zoom and its held pixel.
  await open(page, 'texto.ppm');
  const text = page.getByRole('img', { name: 'Picture drawn by texto.ppm' });
  await expect.poll(() => drawn(text)).toEqual([2, 1]);
  await zoomTo(page, '1600 %');
  await pointAt(page, text, 1, 0);
  await expect(line).toContainText('x 1 · y 0');
  await expect(line).toContainText('R 0 · G 0 · B 255');
  await open(page, 'puntos.png');
  await expect(zoomGroup(page)).toContainText('3200 %');
  await expect(line).toContainText('x 2 · y 0');
  await expect(line).toContainText('Held');
  expect(problems).toEqual([]);
});

test('past 400 % the pixels are sharp squares, or whenever enlarged with Sharp pixels, and the one the mouse is on is the one the inspector reads', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'lena.ppm');
  const picture = pictureOf(page, 'lena.ppm');
  await expect.poll(() => drawn(picture)).toEqual([2, 1]);
  const choice = zoomGroup(page).getByRole('checkbox', { name: 'Sharp pixels' });
  await expect(choice).not.toBeChecked();
  await zoomTo(page, '400 %');
  await expect(picture).toHaveCSS('image-rendering', 'auto');
  await page.keyboard.press('+');
  await expect(zoomGroup(page)).toContainText('600 %');
  await expect(picture).toHaveCSS('image-rendering', 'pixelated');

  // Sharp pixels: each pixel a square whenever the picture is enlarged, and smoothed at its own size or smaller, as before.
  await page.keyboard.press('0');
  await page.keyboard.press('-');
  await expect(zoomGroup(page)).toContainText('75 %');
  await choice.check();
  await expect(picture).toHaveCSS('image-rendering', 'auto');
  await regionOf(page, 'lena.ppm').focus();
  await zoomTo(page, '150 %');
  await expect(picture).toHaveCSS('image-rendering', 'pixelated');
  // The choice is the IDE's, for every picture while it is open: another picture has it, and nothing is stored on the computer.
  await open(page, 'puntos.png');
  const dots = pictureOf(page, 'puntos.png');
  await expect.poll(() => drawn(dots)).toEqual([3, 2]);
  await expect(zoomGroup(page).getByRole('checkbox', { name: 'Sharp pixels' })).toBeChecked();
  await zoomTo(page, '200 %', regionOf(page, 'puntos.png'));
  await expect(dots).toHaveCSS('image-rendering', 'pixelated');
  await zoomGroup(page).getByRole('checkbox', { name: 'Sharp pixels' }).uncheck();
  await expect(dots).toHaveCSS('image-rendering', 'auto');
  expect(await page.evaluate(() => window.__storage)).toEqual([]);
  await open(page, 'lena.ppm');
  await expect.poll(() => drawn(picture)).toEqual([2, 1]);
  await expect(choice).not.toBeChecked();
  await expect(picture).toHaveCSS('image-rendering', 'auto');
  await zoomTo(page, '3200 %', regionOf(page, 'lena.ppm'));
  // On the screen, a row across the picture (64 pixels wide): red, then blue, and no colour between them.
  const box = await picture.boundingBox();
  const shot = await page.screenshot({ clip: { x: box.x, y: box.y + 16, width: 64, height: 1 } });
  const row = await page.evaluate(async data => {
    const image = new Image();
    image.src = `data:image/png;base64,${data}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    canvas.width = image.width; canvas.height = image.height;
    const context = canvas.getContext('2d');
    context.drawImage(image, 0, 0);
    const pixels = context.getImageData(0, 0, canvas.width, 1).data;
    return Array.from({ length: canvas.width }, (_, i) => [pixels[i * 4], pixels[i * 4 + 1], pixels[i * 4 + 2]].join(','));
  }, shot.toString('base64'));
  const inner = row.slice(1, -1); // the edges may fall between two pixels of the screen
  expect(new Set(inner)).toEqual(new Set(['255,0,0', '0,0,255']));
  const turn = inner.indexOf('0,0,255');
  expect(inner.slice(turn).every(colour => colour === '0,0,255')).toBe(true);
  expect(Math.abs(turn + 1 - 32)).toBeLessThanOrEqual(1);
  // Either side of the turn, the inspector reads the square the mouse is on.
  await page.mouse.move(box.x + 30.5, box.y + 16);
  await expect(readout(page)).toContainText('x 0 · y 0');
  await expect(readout(page)).toContainText('#FF0000');
  await page.mouse.move(box.x + 33.5, box.y + 16);
  await expect(readout(page)).toContainText('x 1 · y 0');
  await expect(readout(page)).toContainText('#0000FF');
  expect(problems).toEqual([]);
});

test('a held pixel the keys move out of view is scrolled into it', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'salida.png');
  await expect.poll(() => drawn(pictureOf(page, 'salida.png'))).toEqual([40, 20]);
  await zoomTo(page, '3200 %');
  const region = regionOf(page, 'salida.png');
  await page.keyboard.press('Shift+ArrowRight');
  await expect(readout(page)).toContainText('Held');
  for (let i = 0; i < 40; i += 1) await page.keyboard.press('Shift+ArrowRight');
  for (let i = 0; i < 20; i += 1) await page.keyboard.press('Shift+ArrowDown');
  await expect(readout(page)).toContainText('x 39 · y 19');
  const room = await region.boundingBox();
  const mark = await page.locator('.pixel-mark').boundingBox();
  expect(mark.x).toBeGreaterThanOrEqual(room.x);
  expect(mark.y).toBeGreaterThanOrEqual(room.y);
  expect(mark.x + mark.width).toBeLessThanOrEqual(room.x + room.width);
  expect(mark.y + mark.height).toBeLessThanOrEqual(room.y + room.height);
  expect(problems).toEqual([]);
});

test('the picture has no critical accessibility problems while it is read, shown or cannot be, and nothing is written to the student\'s computer', async ({ page }) => {
  test.setTimeout(60_000); // four scans, which WebKit takes its time over
  await start(page);
  const scan = async label => {
    // The exam toolbar is the question exams' own; it is left out as in tests/ui/workspace.spec.js.
    const result = await new AxeBuilder({ page }).exclude('header.toolbar').analyze();
    const serious = result.violations.filter(violation => ['critical', 'serious'].includes(violation.impact));
    expect(serious.map(v => `${v.impact} ${v.id}: ${v.help} :: ${v.nodes.map(n => n.target.join(' ')).join(' | ')}`), label).toEqual([]);
  };
  await saveLarge(page, 'grande.png', 2 * MiB);
  await server(page, 'server.pieceDelay = 600');
  await open(page, 'grande.png');
  await expect(page.getByRole('progressbar', { name: 'Reading grande.png' })).toBeVisible();
  await scan('a picture being read');
  await server(page, 'server.pieceDelay = 0');
  await open(page, 'salida.png');
  await expect(pictureOf(page, 'salida.png')).toBeVisible();
  await scan('a picture shown');
  await server(page, 'server.externalDelete("salida.png")');
  await expect(page.getByText('This file no longer exists. The picture is the last one read.')).toBeVisible();
  await scan('a picture whose file is gone');
  await open(page, 'notas.png');
  await expect(page.getByText(/cannot be shown as a picture/)).toBeVisible();
  await scan('a file that is not a picture');
  expect(await page.evaluate(() => window.__storage)).toEqual([]);
  expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
  expect(await page.evaluate(async () => (await indexedDB.databases?.() ?? []).length)).toBe(0);
});
