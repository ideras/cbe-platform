// A Markdown file of the workspace (docs/guide.md, a README) is shown as a document (docs/workspace/student-ide.md, "Editor"). The
// application turns its text into HTML with the Markdown of the exam's instructions (RenderMarkdown, shared/examdoc); the rules here
// take that HTML the rest of the way: what survives of it, where its links go and where its pictures come from.
//
// Nothing in the document may load or navigate on its own. Links lose their address: a link to another file of the workspace or to a
// heading is followed by the page, a link to the Internet is never followed. Pictures lose theirs too: the page reads each one from the
// workspace and shows it from a data: address. A heading's id becomes data-anchor, so a document cannot take an id the page uses.

import { sanitizeWith } from '../../../../../shared/exam/sanitize.js';
import { dirname } from './paths.js';
import { looksLikeSvg, svgDataUri } from './picture.js';

// A file shown as a document: its name ends in .md or .markdown, in any case.
export const isMarkdownPath = path => /\.(md|markdown)$/i.test(String(path ?? ''));

const MAX_TEXT = 500;
const MAX_ADDRESS = 2048;
const shortText = value => [...value].length <= MAX_TEXT;
const documentRules = {
  allowed: {
    P: [], BR: [], HR: [], H1: ['id'], H2: ['id'], H3: ['id'], H4: ['id'], H5: ['id'], H6: ['id'], BLOCKQUOTE: [],
    UL: [], OL: ['start'], LI: [], STRONG: [], EM: [], DEL: [], CODE: ['class'], PRE: [],
    TABLE: [], THEAD: [], TBODY: [], TR: [], TH: ['align'], TD: ['align'],
    A: ['href', 'title'], IMG: ['src', 'alt', 'title'],
  },
  values: {
    id: /^[\p{L}\p{N}_-]{1,256}$/u,
    class: /^language-[A-Za-z0-9+#_.-]{1,32}$/,
    align: /^(left|center|right)$/,
    start: /^[0-9]{1,6}$/,
    href: value => value.length <= MAX_ADDRESS,
    src: value => value.length <= MAX_ADDRESS,
    alt: shortText,
    title: shortText,
  },
  keep: () => true,
};

const decode = text => { try { return decodeURIComponent(text); } catch { return null; } };
const scheme = /^[a-z][a-z0-9+.-]*:/i;
const dataPicture = /^data:image\/(?:png|jpeg|gif|webp);base64,[A-Za-z0-9+/]+={0,2}$/;

// Where an address written in the document at `from` leads:
//   { kind: 'anchor', anchor }        a heading of the same document ('' is its top)
//   { kind: 'file', path, anchor }    a file of the workspace, from /work down, and a heading of it ('' when none)
//   { kind: 'folder', path }          a folder of the workspace
//   { kind: 'external', address }     somewhere outside the workspace (a page on the Internet, an e-mail address)
//   { kind: 'data', address }         a picture written in the address itself
//   { kind: 'outside' }               a path that climbs above /work
//   { kind: 'none' }                  nothing, or an address that cannot be read
// A path is relative to the document's folder; one that starts with / is from /work, as a repository's links are from its root.
export function resolveAddress(from, address) {
  const text = String(address ?? '').trim();
  if (text === '') return { kind: 'none' };
  if (text.startsWith('//')) return { kind: 'external', address: text };
  if (scheme.test(text)) return dataPicture.test(text) ? { kind: 'data', address: text } : { kind: 'external', address: text };
  const hash = text.indexOf('#');
  const anchor = hash < 0 ? '' : decode(text.slice(hash + 1));
  const written = (hash < 0 ? text : text.slice(0, hash)).replace(/\?.*$/, '');
  if (anchor === null) return { kind: 'none' };
  if (written === '') return { kind: 'anchor', anchor };
  const decoded = decode(written);
  if (decoded === null || decoded.includes('\\') || decoded.includes('\0')) return { kind: 'none' };
  const parts = decoded.startsWith('/') || dirname(String(from ?? '')) === '' ? [] : dirname(String(from)).split('/');
  for (const name of decoded.split('/')) {
    if (name === '' || name === '.') continue;
    if (name === '..') { if (parts.length === 0) return { kind: 'outside' }; parts.pop(); continue; }
    parts.push(name);
  }
  const path = parts.join('/');
  if (path === '' || decoded.endsWith('/')) return { kind: 'folder', path };
  return { kind: 'file', path, anchor };
}

// The kind of picture its first bytes say it is, or ''.
export function pictureType(bytes) {
  const b = bytes ?? [];
  const starts = (...head) => head.every((value, i) => b[i] === value);
  if (starts(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)) return 'image/png';
  if (starts(0xff, 0xd8, 0xff)) return 'image/jpeg';
  if (starts(0x47, 0x49, 0x46, 0x38) && (b[4] === 0x37 || b[4] === 0x39) && b[5] === 0x61) return 'image/gif';
  if (starts(0x52, 0x49, 0x46, 0x46) && b[8] === 0x57 && b[9] === 0x45 && b[10] === 0x42 && b[11] === 0x50) return 'image/webp';
  return '';
}

const base64 = /^[A-Za-z0-9+/]*={0,2}$/;
const fromBase64 = data => { const text = atob(data); const bytes = new Uint8Array(text.length); for (let i = 0; i < text.length; i += 1) bytes[i] = text.charCodeAt(i); return bytes; };

// The address a picture is drawn from, made from the bytes the agent sent (fs.read_bytes, base64): { src } for a PNG, a JPEG, a GIF, a
// WebP or an SVG, else { problem }.
export function pictureFromData(data) {
  const text = String(data ?? '');
  if (text === '') return { problem: 'the file is empty' };
  if (text.length % 4 !== 0 || !base64.test(text)) return { problem: 'it could not be read' };
  const bytes = fromBase64(text);
  const type = pictureType(bytes);
  if (type) return { src: `data:${type};base64,${text}` };
  const svg = new TextDecoder('utf-8', { fatal: false }).decode(bytes);
  if (looksLikeSvg(svg)) return { src: svgDataUri(svg) };
  return { problem: 'it is not a PNG, JPEG, GIF, WebP or SVG picture' };
}

// What a picture that could not be read says, from the agent's answer.
export function pictureProblem(reply) {
  switch (reply?.code) {
    case 'NOT_FOUND': return 'the file is not in the workspace';
    case 'TOO_LARGE': return 'the file is larger than 1 MiB';
    case 'BINARY': return 'it is not an SVG picture';
    case 'BAD_PATH': return 'that is not a file';
    // An image built before the agent could send bytes: its agent does not know fs.read_bytes. Its SVG pictures still show.
    case 'BAD_REQUEST': return 'this workspace can show SVG pictures only';
    default: return reply?.message ? String(reply.message) : 'it could not be read';
  }
}

// The document's HTML, as the page shows it: sanitized, its headings marked with data-anchor, its links and pictures without their
// addresses. A link keeps where it goes in data-target (a path from /work and #heading, or #heading); a picture of the workspace keeps
// its path in data-path, and one written in its address keeps it in data-src. `from` is the document's own path.
export function prepareDocument(html, from) {
  const template = sanitizeWith(html, documentRules);
  const root = template.content;
  for (const heading of root.querySelectorAll('[id]')) {
    heading.dataset.anchor = heading.id;
    heading.removeAttribute('id');
  }
  for (const link of root.querySelectorAll('a')) {
    const target = resolveAddress(from, link.getAttribute('href'));
    link.removeAttribute('href');
    if (target.kind === 'anchor' || target.kind === 'file' || target.kind === 'folder') {
      const where = target.kind === 'anchor' ? `#${target.anchor}` : target.kind === 'folder' ? `${target.path}/` : `${target.path}${target.anchor ? `#${target.anchor}` : ''}`;
      link.dataset.target = where;
      link.setAttribute('role', 'link');
      link.setAttribute('tabindex', '0');
      if (!link.title) link.title = target.kind === 'anchor' ? 'Go to this part of the document' : `Opens ${where.replace(/#.*$/, '') || '/'}`;
    } else {
      // A page on the Internet is not opened during the exam: the link stays as text, and says where it pointed.
      const text = document.createElement('span');
      text.className = 'external';
      text.title = target.kind === 'external' ? `${target.address} (links to the Internet are not opened during the exam)` : 'This link leads nowhere in the workspace.';
      text.replaceChildren(...link.childNodes);
      link.replaceWith(text);
    }
  }
  for (const picture of root.querySelectorAll('img')) {
    const source = resolveAddress(from, picture.getAttribute('src'));
    picture.removeAttribute('src');
    if (source.kind === 'file') picture.dataset.path = source.path;
    else if (source.kind === 'data') picture.dataset.src = source.address;
    else picture.dataset.problem = source.kind === 'external' ? 'pictures from the Internet are not shown during the exam' : 'its address is not a file of the workspace';
  }
  return template.innerHTML;
}
