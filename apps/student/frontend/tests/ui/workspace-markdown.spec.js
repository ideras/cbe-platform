import { test, expect } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

// A Markdown file of the workspace is shown as a document, with its Markdown a click away (docs/workspace/student-ide.md, "Editor"): the
// documentation an exam's project/ folder brings for the students. Against the in-memory container, as tests/ui/workspace.spec.js; the
// application's renderer is stood in for by tests/fake-markdown.js.

// Pictures as the agent sends them: a PNG of 40 × 20 and a JPEG of 30 × 24, made by Go's encoders.
const PNG = 'iVBORw0KGgoAAAANSUhEUgAAACgAAAAUCAIAAABwJOjsAAAAKElEQVR4nGJhSDvDMBCACcYYtXjU4lGLRy0etXjU4lGLRy0e/hYDBgAtDAFdWbWnywAAAABJRU5ErkJggg==';
const JPEG = '/9j/2wCEABALDA4MChAODQ4SERATGCgaGBYWGDEjJR0oOjM9PDkzODdASFxOQERXRTc4UG1RV19iZ2hnPk1xeXBkeFxlZ2MBERISGBUYLxoaL2NCOEJjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY//AABEIABgAHgMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIygQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqCg4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/2gAMAwEAAhEDEQA/AMyiiivHPpgooooAKKKKACiiigD/2Q==';
const svg = (width, label) => `<?xml version="1.0"?>\n<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="50"><rect width="${width}" height="50" fill="white"/><text x="5" y="30">${label}</text></svg>\n`;
const filler = n => Array.from({ length: n }, (_, i) => `Paragraph ${i + 1} of the text, long enough to make the document scroll.`).join('\n\n');

const readme = `# Laboratorio de compiladores

Lea [la guía del lexer](docs/guía.md#uso-del-lexer), [el código](src/main.cpp) y [las reglas](#reglas).

| Token | Regex |
|---|---|
| ID | \`[a-z]+\` |

\`\`\`cpp
int main() { return 0; }
\`\`\`

- Un [archivo que falta](docs/missing.md)
- La [carpeta de documentos](docs/)
- Una [página de Internet](https://example.org/lexer)

${filler(30)}

## Reglas

No se permite copiar.

${filler(20)}
`;

const guide = `# Guía

${filler(25)}

## Uso del lexer

Ejecute \`make lexer\`. Vuelva al [inicio](../README.md).

![El autómata](img/dfa.svg "DFA")

![El árbol](../img/tree.png)

![La foto](../img/photo.jpg)

![El que falta](img/none.png)

![De Internet](https://example.org/x.png)

${filler(20)}
`;

const project = {
  'Makefile': 'all:\n\techo build\n',
  'src/main.cpp': 'int main() { return 0; }\n',
  'README.md': readme,
  'docs/guía.md': guide,
  'docs/img/dfa.svg': svg(120, 'q0 q1'),
  'img/tree.png': { base64: PNG },
  'img/photo.jpg': { base64: JPEG },
  'empty.md': '',
};

async function start(page, options = {}, viewport = { width: 1280, height: 800 }) {
  await page.setViewportSize(viewport);
  const problems = [];
  page.on('pageerror', error => problems.push(`pageerror: ${error.message}`));
  page.on('console', message => { if (message.type() === 'error') problems.push(`console: ${message.text()}`); });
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
const write = (page, path, content) => server(page, 'server.externalWrite(value[0], value[1])', [path, content]);
const open = (page, name) => page.getByRole('treeitem', { name, exact: true }).click();
const documentOf = (page, name) => page.getByRole('region', { name: `${name} (document)` });
const editorOf = (page, name) => page.getByRole('textbox', { name: `Editor for ${name}` });
const viewButton = (page, name) => page.getByRole('button', { name, exact: true });
const toast = (page, text) => page.getByRole('status').filter({ hasText: text });
const scrollOf = locator => locator.evaluate(element => element.scrollTop);
// Where a heading is, from the top of the document's room.
const headingTop = (region, name) => region.getByRole('heading', { name }).evaluate(heading => heading.getBoundingClientRect().top - heading.closest('[role="region"]').getBoundingClientRect().top);

test('a Markdown file opens as its document, and Source shows its Markdown in the editor', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'README.md');
  const doc = documentOf(page, 'README.md');
  await expect(doc).toBeVisible();
  await expect(doc).toBeFocused();
  await expect(doc.getByRole('heading', { level: 1, name: 'Laboratorio de compiladores' })).toBeVisible();
  await expect(doc.getByRole('table')).toContainText('[a-z]+');
  await expect(doc.locator('pre code.language-cpp')).toHaveText('int main() { return 0; }\n');
  await expect(editorOf(page, 'README.md')).toBeHidden();
  await expect(page.getByRole('group', { name: 'Show README.md as' })).toBeVisible();
  await expect(viewButton(page, 'Preview')).toHaveAttribute('aria-pressed', 'true');
  // The document is text: the pane's A− and A+ size it, as they size the instructions.
  const size = () => doc.evaluate(element => parseFloat(getComputedStyle(element).fontSize));
  const before = await size();
  await page.getByRole('button', { name: /Larger code text/ }).click();
  await expect.poll(size).toBeGreaterThan(before);
  await expect(doc).toBeFocused();

  await viewButton(page, 'Source').click();
  const editor = editorOf(page, 'README.md');
  await expect(editor).toBeVisible();
  await expect(editor).toBeFocused();
  await expect(editor).toContainText('# Laboratorio de compiladores');
  await expect(doc).toBeHidden();
  await expect(viewButton(page, 'Source')).toHaveAttribute('aria-pressed', 'true');

  // What is typed in Source shows in the document before it is saved.
  await page.keyboard.press('Control+Home');
  await page.keyboard.type('# Nuevo título\n\n');
  await viewButton(page, 'Preview').click();
  await expect(doc.getByRole('heading', { level: 1, name: 'Nuevo título' })).toBeVisible();
  await expect(doc).toBeFocused();
  await expect.poll(() => server(page, 'server.files.get("README.md").startsWith("# Nuevo título")')).toBe(true);
  expect(problems).toEqual([]);
});

test('links go to a heading, to another document and its heading, and to a file; one that leads nowhere says so', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'README.md');
  const doc = documentOf(page, 'README.md');
  // A heading of the same document: scrolled to the top of the room, and the keyboard goes on from it.
  await doc.getByRole('link', { name: 'las reglas' }).click();
  await expect.poll(() => headingTop(doc, 'Reglas')).toBeLessThan(40);
  await expect(doc.getByRole('heading', { name: 'Reglas' })).toBeFocused();
  // The scroll goes with the document while another tab is in front.
  const scrolled = await scrollOf(doc);
  expect(scrolled).toBeGreaterThan(200);
  await open(page, 'Makefile');
  await page.getByRole('tab', { name: /README\.md/ }).click();
  await expect.poll(() => scrollOf(documentOf(page, 'README.md'))).toBe(scrolled);

  // Another document, scrolled to the heading the link names (the address is percent-encoded, with an accent, in a folder).
  await doc.evaluate(element => { element.scrollTop = 0; });
  await doc.getByRole('link', { name: 'la guía del lexer' }).click();
  const guideDoc = documentOf(page, 'guía.md');
  await expect(page.getByRole('tab', { name: /guía\.md/ })).toHaveAttribute('aria-selected', 'true');
  await expect.poll(() => headingTop(guideDoc, 'Uso del lexer')).toBeLessThan(40);
  await expect(guideDoc.getByRole('heading', { name: 'Uso del lexer' })).toBeFocused();
  // Back with a relative path that climbs out of docs/.
  await guideDoc.getByRole('link', { name: 'inicio' }).click();
  await expect(page.getByRole('tab', { name: /README\.md/ })).toHaveAttribute('aria-selected', 'true');

  // A code file opens in the editor, from the keyboard too.
  await documentOf(page, 'README.md').getByRole('link', { name: 'el código' }).focus();
  await page.keyboard.press('Enter');
  await expect(editorOf(page, 'src/main.cpp')).toBeVisible();
  await page.getByRole('tab', { name: /README\.md/ }).click();

  // A file that is not there, and a folder, open nothing and say why.
  const tabs = await page.getByRole('tab').count();
  await documentOf(page, 'README.md').getByRole('link', { name: 'archivo que falta' }).click();
  await expect(toast(page, 'docs/missing.md, which is not in the workspace')).toBeVisible();
  await documentOf(page, 'README.md').getByRole('link', { name: 'carpeta de documentos' }).click();
  await expect(toast(page, 'the folder docs/')).toBeVisible();
  await expect(page.getByRole('tab')).toHaveCount(tabs);
  expect(problems).toEqual([]);
});

test('pictures of the workspace are shown: SVG, PNG and JPEG; a missing one and one from the Internet say why they are not', async ({ page }) => {
  const external = [];
  await page.route('**/*', route => { if (!/^(http:\/\/127\.0\.0\.1:4178\/|data:)/.test(route.request().url())) { external.push(route.request().url()); return route.abort(); } return route.continue(); });
  const problems = await start(page);
  await open(page, 'README.md');
  await documentOf(page, 'README.md').getByRole('link', { name: 'la guía del lexer' }).click();
  const doc = documentOf(page, 'guía.md');
  const natural = name => doc.getByRole('img', { name, exact: true }).evaluate(img => (img.complete ? img.naturalWidth : 0));
  await expect.poll(() => natural('El autómata')).toBe(120);
  await expect.poll(() => natural('El árbol')).toBe(40);
  await expect.poll(() => natural('La foto')).toBe(30);
  expect(await doc.getByRole('img', { name: 'El árbol' }).getAttribute('src')).toMatch(/^data:image\/png;base64,/);
  expect(await doc.getByRole('img', { name: 'La foto' }).getAttribute('src')).toMatch(/^data:image\/jpeg;base64,/);
  expect(await doc.getByRole('img', { name: 'El autómata' }).getAttribute('title')).toBe('DFA');
  await expect(doc.getByText('Picture not shown: El que falta (docs/img/none.png): the file is not in the workspace.')).toBeVisible();
  await expect(doc.getByText('Picture not shown: De Internet: pictures from the Internet are not shown during the exam.')).toBeVisible();
  // Each picture was read once; nothing was asked of anywhere else.
  const reads = await server(page, 'server.requests.filter(r => r.type === "fs.read_bytes" || (r.type === "fs.read" && r.path.endsWith(".svg"))).map(r => r.path).sort()');
  expect(reads).toEqual(['docs/img/dfa.svg', 'docs/img/none.png', 'img/photo.jpg', 'img/tree.png']);
  expect(external).toEqual([]);

  // A program that draws the automaton again has it shown again.
  await write(page, 'docs/img/dfa.svg', svg(200, 'q0 q1 q2'));
  await expect.poll(() => natural('El autómata')).toBe(200);
  // Shown again, the document is where it was left, though its pictures come in after its text.
  await doc.evaluate(element => { element.scrollTop = element.scrollHeight; });
  const bottom = await scrollOf(doc);
  expect(bottom).toBeGreaterThan(500);
  await open(page, 'Makefile');
  await page.getByRole('tab', { name: /guía\.md/ }).click();
  await expect.poll(() => natural('El árbol')).toBe(40);
  await expect.poll(() => scrollOf(documentOf(page, 'guía.md'))).toBe(bottom);
  // The link to the Internet is text: it says where it pointed, and a click goes nowhere.
  await documentOf(page, 'guía.md').getByRole('link', { name: 'inicio' }).click();
  const readmeDoc = documentOf(page, 'README.md');
  const outside = readmeDoc.getByText('página de Internet');
  await expect(outside).toHaveAttribute('title', /^https:\/\/example\.org\/lexer \(links to the Internet are not opened during the exam\)$/);
  await expect(readmeDoc.getByRole('link', { name: 'página de Internet' })).toHaveCount(0);
  await outside.click();
  await page.waitForTimeout(300);
  expect(page.url()).toBe('http://127.0.0.1:4178/');
  expect(page.frames()).toHaveLength(1);
  expect(external).toEqual([]);
  expect(problems).toEqual([]);
});

test('a workspace whose agent is older than fs.read_bytes still shows its SVG pictures, and says why the others are not', async ({ page }) => {
  const problems = await start(page);
  await server(page, 'server.oldAgent = true');
  await open(page, 'README.md');
  await documentOf(page, 'README.md').getByRole('link', { name: 'la guía del lexer' }).click();
  const doc = documentOf(page, 'guía.md');
  await expect.poll(() => doc.getByRole('img', { name: 'El autómata', exact: true }).evaluate(img => (img.complete ? img.naturalWidth : 0))).toBe(120);
  await expect(doc.getByText('Picture not shown: El árbol (img/tree.png): this workspace can show SVG pictures only.')).toBeVisible();
  await expect(doc.getByText('Picture not shown: La foto (img/photo.jpg): this workspace can show SVG pictures only.')).toBeVisible();
  expect(problems).toEqual([]);
});

test('nothing in a document runs, loads or takes an id of the page', async ({ page }) => {
  const external = [];
  await page.route('**/*', route => { if (!/^(http:\/\/127\.0\.0\.1:4178\/|data:)/.test(route.request().url())) { external.push(route.request().url()); return route.abort(); } return route.continue(); });
  // The application's renderer leaves raw HTML out; the stand-in lets these lines through, so this is the page's own sanitizing at work.
  const hostile = `# Terminal panel

<script>window.__mdRan = 'script'</script>
<img src="x.png" onerror="window.__mdRan = 'onerror'">
<iframe src="http://198.51.100.7/frame.html"></iframe>
<a href="javascript:window.__mdRan='link'">run</a> <a href="http://198.51.100.7/page" target="_blank">away</a>
<p style="background: url(http://198.51.100.7/bg.png)" onclick="window.__mdRan = 'click'">styled</p>
<form action="http://198.51.100.7/post"><input name="pin"></form>

[Go to the second heading](#panel-de-terminal)

![Workspace picture](img/tree.png)

![Inline picture](data:image/png;base64,${PNG})

![Outside the workspace](../outside.png)

## Panel de terminal
`;
  const problems = await start(page, { files: { ...project, 'hostile.md': hostile } });
  await open(page, 'hostile.md');
  const doc = documentOf(page, 'hostile.md');
  await expect(doc.getByRole('heading', { name: 'Terminal panel' })).toBeVisible();
  const jump = doc.getByRole('link', { name: 'Go to the second heading' });
  await expect(jump).toHaveAttribute('data-target', '#panel-de-terminal');
  await jump.click();
  await expect(doc.getByRole('heading', { name: 'Panel de terminal' })).toBeFocused();
  const workspacePicture = doc.getByRole('img', { name: 'Workspace picture' });
  await expect(workspacePicture).toHaveAttribute('data-path', 'img/tree.png');
  await expect(workspacePicture).toHaveAttribute('src', /^data:image\/png;base64,/);
  const inlinePicture = doc.getByRole('img', { name: 'Inline picture' });
  await expect(inlinePicture).toHaveAttribute('data-src', `data:image/png;base64,${PNG}`);
  await expect.poll(() => inlinePicture.evaluate(img => img.naturalWidth)).toBe(40);
  await expect(doc.getByText('Picture not shown: Outside the workspace: its address is not a file of the workspace.')).toBeVisible();
  await doc.getByText('styled').click();
  await doc.getByText('run').click();
  await doc.getByText('away').click();
  await page.waitForTimeout(500);
  expect(await page.evaluate(() => window.__mdRan)).toBeUndefined();
  expect(await doc.locator('script, iframe, form, input, [style], [onclick], [onerror], [href], [target], [id]').count()).toBe(0);
  // The heading's id is data-anchor: the page's own #terminal-panel is still the only one.
  expect(await doc.locator('h1').getAttribute('data-anchor')).toBe('terminal-panel');
  expect(await page.evaluate(() => document.querySelectorAll('[id="terminal-panel"]').length)).toBeLessThanOrEqual(1);
  expect(await page.evaluate(() => document.getElementById('terminal-panel')?.closest('[role="region"][aria-label$="(document)"]') ?? null)).toBeNull();
  expect(page.url()).toBe('http://127.0.0.1:4178/');
  expect(page.frames()).toHaveLength(1);
  expect(external).toEqual([]);
  expect(problems).toEqual([]);
});

test('an empty Markdown file opens in the editor to be written, and stays there until Preview', async ({ page }) => {
  const problems = await start(page);
  await open(page, 'empty.md');
  const editor = editorOf(page, 'empty.md');
  await expect(editor).toBeVisible();
  await expect(editor).toBeFocused();
  await expect(viewButton(page, 'Source')).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.type('# Mis notas\n\nUna línea.');
  await page.waitForTimeout(300);
  await expect(editor).toBeVisible();
  await viewButton(page, 'Preview').click();
  await expect(documentOf(page, 'empty.md').getByRole('heading', { name: 'Mis notas' })).toBeVisible();
  expect(problems).toEqual([]);
});

test('a document that cannot be rendered says so, and its source is a click away', async ({ page }) => {
  const problems = await start(page);
  await page.evaluate(() => window.__studentHarness.markdownFailure('the document is not UTF-8 text'));
  await open(page, 'README.md');
  const doc = documentOf(page, 'README.md');
  await expect(doc.getByText('README.md cannot be shown as a document: the document is not UTF-8 text')).toBeVisible();
  await doc.getByRole('button', { name: 'Show the source' }).click();
  await expect(editorOf(page, 'README.md')).toBeFocused();
  expect(problems).toEqual([]);
});

test('code copied from a document can be pasted into a file', async ({ page, browserName }) => {
  test.skip(browserName !== 'chromium', 'the clipboard permissions are Chromium\'s');
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await start(page);
  await open(page, 'README.md');
  const code = documentOf(page, 'README.md').locator('pre code');
  await code.selectText();
  await page.keyboard.press('Control+C');
  await open(page, 'Makefile');
  const editor = editorOf(page, 'Makefile');
  await editor.click();
  await page.keyboard.press('Control+End');
  await page.keyboard.press('Control+V');
  await expect(editor).toContainText('int main() { return 0; }');
  await expect(toast(page, 'Pasting text from outside the exam is not allowed')).toHaveCount(0);
});

// The table of an exam's reference sheet (Procesamiento Multimedia, 2026-12-04): a column of text between two of code.
const apiRows = [
  ['`cv2.imread(ruta, modo)`', 'Lee una imagen. `IMREAD_COLOR` da tres canales en orden BGR. Si no puede leerla, devuelve `None`.', '`foto = cv2.imread("mapa.jpg", cv2.IMREAD_COLOR)`'],
  ['`cv2.imwrite(ruta, imagen)`', 'Guarda una imagen; la extensión indica el formato. Devuelve un booleano y no crea carpetas.', '`guardada = cv2.imwrite("dibujo.bmp", dibujo)`'],
  ['`cv2.resize(imagen, dsize, interpolation=...)`', 'Devuelve una imagen del tamaño pedido. `INTER_AREA` es útil al reducir.', '`muestra = cv2.resize(poster, (90, 60), interpolation=cv2.INTER_AREA)`'],
];
const apiTable = `| Función | Qué hace | Ejemplo |\n|---|---|---|\n${apiRows.map(row => `| ${row.join(' | ')} |`).join('\n')}\n`;
const codeHTML = text => text.replace(/`([^`]*)`/g, (_, code) => `<code>${code.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;')}</code>`);
const apiTableHTML = `<h3>Imágenes</h3><table><thead><tr><th>Función</th><th>Qué hace</th><th>Ejemplo</th></tr></thead><tbody>${apiRows.map(row => `<tr>${row.map(cell => `<td>${codeHTML(cell)}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
// How a table is laid out: the width of each column, and whether it is wider than its room.
const layoutOf = table => table.evaluate(element => ({
  columns: [...element.querySelectorAll('th')].map(cell => Math.round(cell.getBoundingClientRect().width)),
  room: element.clientWidth, needs: element.scrollWidth,
  // The lines of each cell of text: its words' height (the cell is as tall as its row, which the code beside it may make taller).
  lines: [...element.querySelectorAll('td:nth-child(2)')].map(cell => {
    const range = document.createRange();
    range.selectNodeContents(cell);
    return Math.round(range.getBoundingClientRect().height / parseFloat(getComputedStyle(cell).lineHeight));
  }),
}));
function expectReadable(layout, lines = null) {
  // The table fits its room, and its column of text is not squeezed to a word a line by the code beside it. How many lines that column
  // takes is told only with room to spare (the old style gave it 8 there): in half a pane it depends on the font, which CI's is not.
  expect(layout.needs).toBeLessThanOrEqual(layout.room + 1);
  expect(layout.columns[1]).toBeGreaterThan(0.25 * layout.columns.reduce((a, b) => a + b, 0));
  if (lines !== null) for (const count of layout.lines) expect(count).toBeLessThanOrEqual(lines);
}
// How many lines a piece of a cell's code is drawn on.
const linesOf = (code, text) => code.evaluate((element, piece) => {
  const node = element.firstChild;
  const range = document.createRange();
  range.setStart(node, node.data.indexOf(piece));
  range.setEnd(node, node.data.indexOf(piece) + piece.length);
  return new Set([...range.getClientRects()].map(rect => Math.round(rect.top))).size;
}, text);

test('a table of code examples wraps its code, so its column of text keeps its room, in a document and in the instructions', async ({ page }) => {
  const files = { ...project, 'Consulta.md': `## Consulta\n\n### Imágenes\n\n${apiTable}` };
  await start(page, { files });
  await open(page, 'Consulta.md');
  const doc = documentOf(page, 'Consulta.md');
  await expect(doc.locator('table code').first()).toHaveText('cv2.imread(ruta, modo)');
  expectReadable(await layoutOf(doc.locator('table')), 4);
  // With room, the code is wrapped at its spaces, never inside a name.
  const example = doc.locator('td code').filter({ hasText: 'INTER_AREA)' });
  await expect(example).toHaveText('muestra = cv2.resize(poster, (90, 60), interpolation=cv2.INTER_AREA)');
  expect(await linesOf(example, 'muestra = cv2.resize(poster, (90, 60), interpolation=cv2.INTER_AREA)')).toBeGreaterThan(1);
  expect(await linesOf(example, 'interpolation=cv2.INTER_AREA)')).toBe(1);

  // The instructions, and then the document beside them: two panes, each half as wide, where the table still fits.
  await start(page, { instructions: apiTableHTML, files });
  const reading = page.getByRole('region', { name: 'Instructions', exact: true });
  await expect(reading.locator('table code').first()).toHaveText('cv2.imread(ruta, modo)');
  expectReadable(await layoutOf(reading.locator('table')), 4);
  await open(page, 'Consulta.md');
  await expect(documentOf(page, 'Consulta.md').locator('table')).toBeVisible();
  expectReadable(await layoutOf(reading.locator('table')));
  expectReadable(await layoutOf(documentOf(page, 'Consulta.md').locator('table')));
});

// How wide a document's text is, in the region that scrolls it: the pane's room, the text's (the article, without its padding), and the
// table's (its columns: a table is a block as wide as the text, and its grid is inside it).
const widthsOf = region => region.evaluate(element => {
  const article = element.querySelector('article');
  const style = getComputedStyle(article);
  return {
    pane: element.clientWidth, article: article.getBoundingClientRect().width,
    room: article.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight),
    table: [...article.querySelectorAll('th')].reduce((sum, cell) => sum + cell.getBoundingClientRect().width, 0),
  };
});

test('a document and the instructions take the width of their pane, so a wider window gives their tables more room', async ({ page }) => {
  const files = { ...project, 'Consulta.md': `## Consulta\n\n### Imágenes\n\n${apiTable}` };
  for (const where of ['instructions', 'document']) {
    await start(page, where === 'instructions' ? { instructions: apiTableHTML, files } : { files });
    let region = page.getByRole('region', { name: 'Instructions', exact: true });
    if (where === 'document') { await open(page, 'Consulta.md'); region = documentOf(page, 'Consulta.md'); }
    await expect(region.locator('table')).toBeVisible();
    const narrow = await widthsOf(region);
    await page.setViewportSize({ width: 1800, height: 900 });
    await expect.poll(async () => (await widthsOf(region)).pane).toBeGreaterThan(narrow.pane + 400);
    const wide = await widthsOf(region);
    // The text is as wide as its pane, and the table, which wants more than that, has all of it.
    expect(Math.abs(wide.article - wide.pane), where).toBeLessThanOrEqual(1);
    expect(wide.table, where).toBeGreaterThan(wide.room - 3);
    expect(wide.table, where).toBeGreaterThan(narrow.table + 400);
  }
});

test('a document has no critical accessibility problems, and nothing is written to the student\'s computer', async ({ page }) => {
  await start(page);
  await open(page, 'README.md');
  await documentOf(page, 'README.md').getByRole('link', { name: 'la guía del lexer' }).click();
  await expect.poll(() => documentOf(page, 'guía.md').getByRole('img', { name: 'El árbol' }).evaluate(img => img.naturalWidth)).toBe(40);
  const result = await new AxeBuilder({ page }).exclude('header.toolbar').analyze();
  const serious = result.violations.filter(violation => ['critical', 'serious'].includes(violation.impact));
  expect(serious.map(v => `${v.impact} ${v.id}: ${v.help} :: ${v.nodes.map(n => n.target.join(' ')).join(' | ')}`)).toEqual([]);
  expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
});
