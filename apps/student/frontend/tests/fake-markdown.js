// A stand-in for the application's RenderMarkdown (shared/examdoc's RenderDocument, tested in Go), for the UI tests: enough Markdown for
// the documents they show, written the way goldmark writes it (GitHub's heading ids, percent-encoded addresses). Unlike goldmark it lets
// a line of raw HTML through, so that the tests can see the page's own sanitizing stop it.

const escape = text => text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
const address = text => escape(encodeURI(text));

function slug(text, used) {
  const base = [...text.trim()].map(c => (/[\p{L}\p{N}_-]/u.test(c) ? c.toLowerCase() : /\s/.test(c) ? '-' : '')).join('') || 'section';
  let id = base;
  for (let n = 1; used.has(id); n += 1) id = `${base}-${n}`;
  used.add(id);
  return id;
}

function inline(text) {
  return text.split(/(`[^`]*`)/).map(part => {
    if (part.startsWith('`') && part.endsWith('`') && part.length > 1) return `<code>${escape(part.slice(1, -1))}</code>`;
    return escape(part)
      .replace(/!\[([^\]]*)\]\(([^)\s]+)(?:\s+&quot;([^&]*)&quot;)?\)/g, (_, alt, src, title) => `<img src="${address(src.replace(/&amp;/g, '&'))}" alt="${alt}"${title ? ` title="${title}"` : ''}>`)
      .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, label, href) => `<a href="${address(href.replace(/&amp;/g, '&'))}">${label}</a>`)
      .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
      .replace(/\*([^*]+)\*/g, '<em>$1</em>');
  }).join('');
}

export function renderMarkdown(source) {
  const lines = String(source ?? '').replace(/\r\n?/g, '\n').split('\n');
  const used = new Set();
  const out = [];
  let paragraph = [];
  const flush = () => { if (paragraph.length) out.push(`<p>${inline(paragraph.join('\n'))}</p>`); paragraph = []; };
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    let match;
    if (line.startsWith('```')) {
      flush();
      const language = line.slice(3).trim();
      const code = [];
      for (i += 1; i < lines.length && !lines[i].startsWith('```'); i += 1) code.push(lines[i]);
      out.push(`<pre><code${language ? ` class="language-${escape(language)}"` : ''}>${escape(code.join('\n'))}\n</code></pre>`);
    } else if ((match = /^(#{1,6})\s+(.*)$/.exec(line))) {
      flush();
      const text = match[2].trim();
      out.push(`<h${match[1].length} id="${slug(text.replace(/[*`]/g, ''), used)}">${inline(text)}</h${match[1].length}>`);
    } else if (/^\s*[-*]\s+/.test(line)) {
      flush();
      const items = [];
      for (; i < lines.length && /^\s*[-*]\s+/.test(lines[i]); i += 1) items.push(`<li>${inline(lines[i].replace(/^\s*[-*]\s+/, ''))}</li>`);
      i -= 1;
      out.push(`<ul>\n${items.join('\n')}\n</ul>`);
    } else if (line.startsWith('|')) {
      flush();
      const rows = [];
      for (; i < lines.length && lines[i].startsWith('|'); i += 1) rows.push(lines[i].replace(/^\||\|$/g, '').split('|').map(cell => cell.trim()));
      i -= 1;
      const [head, , ...body] = rows;
      out.push(`<table>\n<thead>\n<tr>\n${head.map(cell => `<th>${inline(cell)}</th>`).join('\n')}\n</tr>\n</thead>\n<tbody>\n${body.map(row => `<tr>\n${row.map(cell => `<td>${inline(cell)}</td>`).join('\n')}\n</tr>`).join('\n')}\n</tbody>\n</table>`);
    } else if (line.startsWith('<')) {
      flush();
      out.push(line);
    } else if (line.trim() === '') {
      flush();
    } else {
      paragraph.push(line);
    }
  }
  flush();
  return out.join('\n');
}
