import { test, expect } from '@playwright/test';

// The pictures of a student's workspace in the review's Files tab (docs/workspace/proctor-view.md, "Files"): drawn by the viewer the
// student's IDE has (shared/theme/picture), with its pixel inspector, read as bytes (WorkspacePicture) or, for an SVG, as text.
const SESSION = '22222222-2222-4222-8222-222222222222'; // the first session of the fake server's roster
const MiB = 1024 * 1024;
const base64 = text => Buffer.from(text, 'latin1').toString('base64');
// A 3 × 2 PNG with alpha: red, green, blue / #0C2238, white at alpha 128, transparent.
const DOTS = 'iVBORw0KGgoAAAANSUhEUgAAAAMAAAACCAYAAACddGYaAAAAHElEQVR42mP4z8DwHwwZ/v9n4FGy+A8EDQxAAACWQArdqg7rjwAAAABJRU5ErkJggg==';
const DOTS_SIZE = Buffer.from(DOTS, 'base64').length;
const P3 = 'P3\n2 1\n255\n255 0 0  0 0 255\n';
const P6 = 'P6\n2 1\n255\n' + String.fromCharCode(255, 0, 0, 0, 0, 255);
const SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20" onload="window.__xss=true"><script>window.__xss=true</script><rect width="40" height="20" fill="#336699"/></svg>';

function data() {
  const file = (path, size) => ({ path, type: 'file', size });
  const picture = (path, data) => ({ path, size: Buffer.from(data, 'base64').length, data });
  return {
    session: { session_id: SESSION, state: 'ready', agent_restarts: 0, done: {},
      snapshots: [{ id: 5, reason: 'final', taken_at: '2035-01-01T22:20:00Z', files: 8, bytes: 300 }],
      submissions: [{ id: 8, snapshot: 5, final: true, submitted_at: '2035-01-01T22:20:00Z', files: 1, bytes: DOTS_SIZE }], terminals: [] },
    trees: {
      'snapshot:5': [{ path: 'out', type: 'dir' }, file('out/puntos.png', DOTS_SIZE), file('out/texto.ppm', P3.length), file('out/cuadro.ppm', P6.length),
        file('out/dibujo.svg', SVG.length), file('out/roto.png', 13), file('out/enorme.png', 11 * MiB), file('out/perdido.png', 40), file('out/main.c', 13)],
      'submission:8': [{ path: 'out', type: 'dir' }, file('out/puntos.png', DOTS_SIZE)] },
    files: {
      'snapshot:5:out/dibujo.svg': { path: 'out/dibujo.svg', size: SVG.length, content: SVG },
      'snapshot:5:out/texto.ppm': { path: 'out/texto.ppm', size: P3.length, content: P3 },
      'snapshot:5:out/main.c': { path: 'out/main.c', size: 13, content: 'int main();\n' } },
    pictures: {
      'snapshot:5:out/puntos.png': picture('out/puntos.png', DOTS),
      'snapshot:5:out/texto.ppm': picture('out/texto.ppm', base64(P3)),
      'snapshot:5:out/cuadro.ppm': picture('out/cuadro.ppm', base64(P6)),
      'snapshot:5:out/roto.png': picture('out/roto.png', base64('not a picture')),
      'submission:8:out/puntos.png': picture('out/puntos.png', DOTS) },
  };
}
async function review(page) {
  await page.addInitScript(value => {
    window.__proctorFake = { ...window.__proctorFake, workspace: { roster: { students: [] }, data: value } };
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => { window.__copied = text; } } });
  }, data());
  await page.goto(`/#/review/${SESSION}`);
  await page.getByRole('tab', { name: /^Files/ }).click();
  await page.getByRole('tree', { name: /Files of the student's workspace/ }).getByRole('treeitem', { name: /^out/ }).click();
}
const openFile = (page, name) => page.getByRole('tree', { name: /Files of the student's workspace/ }).getByRole('treeitem', { name: new RegExp(`^${name.replace('.', '\\.')}`) }).click();
const zoomGroup = page => page.getByRole('group', { name: 'Picture zoom' });
const readout = page => page.locator('p.pixel');
const calls = (page, call, path) => page.evaluate(([call, path]) => window.ProctorHarness.calls.workspace.filter(item => item.call === call && item.path === path), [call, path]);
// Zoom in from the picture's own size until the zoom says `label`.
async function zoomTo(page, label) {
  await zoomGroup(page).getByRole('button', { name: '100 % Actual size' }).click();
  for (let i = 0; i < 20 && (await zoomGroup(page).locator('.level').textContent()).trim() !== label; i += 1) {
    await zoomGroup(page).getByRole('button', { name: '+ Zoom in' }).click();
  }
  await expect(zoomGroup(page).locator('.level')).toHaveText(label);
}
// Where pixel (x, y) of the picture is on the page.
async function pixelPoint(page, x, y) {
  const image = page.locator('.viewer img');
  const box = await image.boundingBox();
  const [width, height] = await image.evaluate(img => [img.naturalWidth, img.naturalHeight]);
  return { x: box.x + ((x + 0.5) * box.width) / width, y: box.y + ((y + 0.5) * box.height) / height };
}
const pointAt = async (page, x, y) => { const at = await pixelPoint(page, x, y); await page.mouse.move(at.x, at.y); };
const clickAt = async (page, x, y) => { const at = await pixelPoint(page, x, y); await page.mouse.click(at.x, at.y); };

test('a PNG of the workspace is its picture, read as bytes from the chosen snapshot or submission, with the pixel inspector', async ({ page }) => {
  const errors = []; page.on('pageerror', e => errors.push(e.message));
  await review(page);
  await openFile(page, 'puntos.png');
  await expect(page.getByRole('region', { name: 'Picture of puntos.png' })).toBeVisible();
  await expect(zoomGroup(page)).toContainText(`PNG · ${DOTS_SIZE} bytes · 3 × 2 px`);
  expect(await calls(page, 'WorkspacePicture', 'out/puntos.png')).toEqual([{ call: 'WorkspacePicture', kind: 'snapshot', id: 5, path: 'out/puntos.png' }]);
  expect(await calls(page, 'WorkspaceFile', 'out/puntos.png')).toEqual([]);
  // The readout changes as the mouse moves: the viewer is not a live region while a picture is shown.
  await expect(page.locator('.viewer')).not.toHaveAttribute('aria-live', /./);
  await expect(readout(page)).toContainText('Point at a pixel to read its value');

  await zoomTo(page, '1600 %');
  await expect(page.locator('.viewer img')).toHaveCSS('image-rendering', 'pixelated');
  await pointAt(page, 0, 0);
  await expect(readout(page)).toContainText('x 0 · y 0');
  await expect(readout(page)).toContainText('R 255 · G 0 · B 0');
  await expect(readout(page)).toContainText('#FF0000');
  await pointAt(page, 1, 1);
  await expect(readout(page)).toContainText('A 128');
  // A click holds a pixel; Shift and the arrows move it; the screen reader is told; Escape lets it go.
  await clickAt(page, 2, 0);
  await expect(readout(page)).toContainText('Held · Esc lets it go');
  await expect(page.getByRole('status').filter({ hasText: /^Pixel x/ })).toHaveText('Pixel x 2, y 0: red 0, green 0, blue 255.');
  await page.mouse.move(5, 5);
  await page.keyboard.press('Shift+ArrowLeft');
  await page.keyboard.press('Shift+ArrowLeft');
  await page.keyboard.press('Shift+ArrowDown');
  await expect(readout(page)).toContainText('x 0 · y 1');
  await expect(readout(page)).toContainText('R 12 · G 34 · B 56');
  await page.keyboard.press('Escape');
  await expect(readout(page)).toContainText('Point at a pixel to read its value');

  // Copy gives the file's name, as it does for any file that is not text.
  await page.getByRole('button', { name: 'Copy file' }).click();
  await expect.poll(() => page.evaluate(() => window.__copied)).toBe('out/puntos.png');
  // The submission's picture is read from the submission.
  await page.getByLabel('Show the files of').selectOption('submission:8');
  await expect(page.getByRole('region', { name: 'Picture of puntos.png' })).toBeVisible();
  expect((await calls(page, 'WorkspacePicture', 'out/puntos.png')).at(-1)).toEqual({ call: 'WorkspacePicture', kind: 'submission', id: 8, path: 'out/puntos.png' });
  // A text file is still text, and the viewer a live region again.
  await page.getByLabel('Show the files of').selectOption('snapshot:5');
  await openFile(page, 'main.c');
  await expect(page.getByRole('region', { name: 'Contents of out/main.c' })).toContainText('int main();');
  await expect(page.locator('.viewer')).toHaveAttribute('aria-live', 'polite');
  expect(errors).toEqual([]);
});

test('an SVG is its picture and never markup, a PPM written as text has the inspector, and both have their source a click away', async ({ page }) => {
  const errors = []; page.on('pageerror', e => errors.push(e.message));
  await review(page);
  await openFile(page, 'dibujo.svg');
  await expect(page.getByRole('region', { name: 'Picture of dibujo.svg' })).toBeVisible();
  await expect(zoomGroup(page)).toContainText('SVG · ');
  await expect(zoomGroup(page)).toContainText('40 × 20 px');
  // An SVG has no pixels to inspect, and its script never runs: it is an image, not part of the page.
  await expect(readout(page)).toHaveCount(0);
  await expect(zoomGroup(page).getByRole('checkbox', { name: 'Sharp pixels' })).toHaveCount(0);
  expect(await page.evaluate(() => window.__xss)).toBeUndefined();
  expect(await page.locator('.viewer script, .room svg').count()).toBe(0);
  const show = page.getByRole('group', { name: 'Show the file as' });
  await expect(show.getByRole('button', { name: 'Picture' })).toHaveAttribute('aria-pressed', 'true');
  await show.getByRole('button', { name: 'Source' }).click();
  await expect(page.getByRole('region', { name: 'Contents of out/dibujo.svg' })).toContainText('<script>window.__xss=true</script>');
  await expect(show.getByRole('button', { name: 'Source' })).toHaveAttribute('aria-pressed', 'true');
  await show.getByRole('button', { name: 'Picture' }).click();
  await expect(page.getByRole('region', { name: 'Picture of dibujo.svg' })).toBeVisible();
  expect(await page.evaluate(() => window.__xss)).toBeUndefined();

  // A PPM written as text: read as bytes, shown with the inspector; its text is read only when it is asked for.
  await openFile(page, 'texto.ppm');
  await expect(zoomGroup(page)).toContainText('PPM (P3)');
  await expect(zoomGroup(page)).toContainText('2 × 1 px');
  await zoomTo(page, '1600 %');
  await pointAt(page, 1, 0);
  await expect(readout(page)).toContainText('R 0 · G 0 · B 255');
  expect(await calls(page, 'WorkspaceFile', 'out/texto.ppm')).toEqual([]);
  await show.getByRole('button', { name: 'Source' }).click();
  await expect(page.getByRole('region', { name: 'Contents of out/texto.ppm' })).toContainText('255 0 0  0 0 255');
  expect(await calls(page, 'WorkspaceFile', 'out/texto.ppm')).toHaveLength(1);
  // Back to the picture where it was left.
  await show.getByRole('button', { name: 'Picture' }).click();
  await expect(zoomGroup(page).locator('.level')).toHaveText('1600 %');
  // A PPM in bytes has no text to show.
  await openFile(page, 'cuadro.ppm');
  await expect(zoomGroup(page)).toContainText('PPM (P6)');
  await expect(show).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('Sharp pixels is one choice for every picture of the review', async ({ page }) => {
  await review(page);
  await openFile(page, 'puntos.png');
  await zoomTo(page, '150 %');
  const image = page.locator('.viewer img');
  await expect(image).toHaveCSS('image-rendering', 'auto');
  await zoomGroup(page).getByRole('checkbox', { name: 'Sharp pixels' }).check();
  await expect(image).toHaveCSS('image-rendering', 'pixelated');
  await openFile(page, 'cuadro.ppm');
  await expect(zoomGroup(page).getByRole('checkbox', { name: 'Sharp pixels' })).toBeChecked();
  await zoomTo(page, '200 %');
  await expect(image).toHaveCSS('image-rendering', 'pixelated');
});

test('a picture too large to show, one that is not a picture and one the server does not give say so', async ({ page }) => {
  await review(page);
  await openFile(page, 'enorme.png');
  await expect(page.getByText('This picture is larger than 10 MiB, so it is not shown.')).toBeVisible();
  expect(await calls(page, 'WorkspacePicture', 'out/enorme.png')).toEqual([]);
  await openFile(page, 'roto.png');
  await expect(page.getByText(/^This file cannot be shown as a picture: it is not a PNG, JPEG/)).toBeVisible();
  await openFile(page, 'perdido.png');
  await expect(page.getByRole('alert')).toContainText('The file could not be read');
});
