<script>
  import { onMount, onDestroy, tick, untrack } from 'svelte';
  import { basename, dirname, isInside } from './paths.js';
  import { isMarkdownPath, prepareDocument } from './markdown.js';
  import { readPicture } from './image.js';

  // A Markdown file of the workspace shown as a document (docs/workspace/student-ide.md, "Editor"): the editor's text (unsaved edits
  // too), made HTML by the application (`render`, the Markdown of the exam's instructions) and taken the rest of the way by markdown.js.
  // Its links are followed here: a heading of this document is scrolled to, another file of the workspace opens in a tab (`onOpen`), and
  // a page on the Internet is never opened. Its pictures are read from the workspace, once each while the document is shown, and again
  // when a program changes them. Where it was scrolled is kept in `place`, for when the tab comes back; `anchors` holds the heading a
  // link of another document asked for (path -> anchor), shown and forgotten as soon as this document is drawn.
  let { model, path, text, render, place, anchors, onOpen = () => {}, onSource = () => {} } = $props();
  let scroller = $state(null);
  let article = $state(null);
  let html = $state('');
  let problem = $state('');
  let drawn = $state(false);
  const pictures = new Map(); // path -> Promise of { src } or { problem, retry }

  const tell = text => model.tell('info', 'markdown-link', text);

  let ticket = 0;
  async function draw(source, from) {
    const mine = ++ticket;
    let next;
    try { next = { html: prepareDocument(await render(source), from), problem: '' }; }
    catch (error) { next = { html: '', problem: String(error?.message ?? error ?? 'The document could not be shown.') }; }
    if (mine !== ticket) return;
    html = next.html; problem = next.problem; drawn = true;
    await tick();
    if (mine !== ticket || !scroller) return;
    if (!anchors.has(from)) { hold = { top: place.top ?? 0 }; holdStill(); }
    showPictures(mine);
  }

  // The pictures come in after the text, and each one changes the height of what is above or below a place: while they come, the document
  // holds still at the heading a link led to, or where it was scrolled when it was shown again. The student's own scrolling (the wheel, a
  // key, the mouse) lets go of it, and so does the last picture.
  let hold = null; // { heading } or { top }
  function holdStill() {
    if (!hold || !scroller) return;
    if (hold.heading) {
      if (!hold.heading.isConnected) { hold = null; return; }
      scroller.scrollTop += hold.heading.getBoundingClientRect().top - scroller.getBoundingClientRect().top - 8;
      place.top = scroller.scrollTop;
    } else scroller.scrollTop = hold.top;
  }
  const letGo = () => { hold = null; };
  // The heading a link led to keeps the keyboard when the pane is given it (the file just opened is focused after it is drawn), until
  // the student moves on.
  let led = null;
  const moveOn = () => { letGo(); led = null; };
  // Drawn again when the text changes: a reload, a save, the source edited and shown again.
  $effect(() => { const source = text; const from = path; untrack(() => draw(source, from)); });
  // A link of another document (or this one, from another tab) asked for a heading of this one.
  $effect(() => {
    const wanted = anchors.get(path);
    if (wanted === undefined || !drawn) return;
    untrack(() => { anchors.delete(path); tick().then(() => jump(wanted)); });
  });

  // ----- pictures ------------------------------------------------------------------------------------------------------------------

  // Each picture is read as the IDE reads one opened from the file tree (image.js): an SVG as text, any other in pieces of bytes.
  const call = (type, fields) => model.call(type, fields);
  function picture(at) {
    if (!pictures.has(at)) pictures.set(at, readPicture(call, at).then(result => { if (result.retry) pictures.delete(at); return result; }));
    return pictures.get(at);
  }
  // A picture that cannot be shown leaves its words in its place: what it was (its alt text) and why it is not there.
  function missing(image, why) {
    const note = document.createElement('span');
    note.className = 'missing';
    note.setAttribute('role', 'img');
    if (image.dataset.path) note.dataset.path = image.dataset.path;
    const alt = image.getAttribute('alt') ?? '';
    const what = image.dataset.path ? ` (${image.dataset.path})` : '';
    note.setAttribute('aria-label', `Picture not shown${alt ? `: ${alt}` : ''}. ${why}.`);
    note.textContent = `Picture not shown${alt ? `: ${alt}` : ''}${what}: ${why}.`;
    image.replaceWith(note);
  }
  const loaded = image => new Promise(resolve => {
    if (image.complete) { resolve(); return; }
    image.addEventListener('load', resolve, { once: true });
    image.addEventListener('error', resolve, { once: true });
  });
  async function showPictures(mine) {
    if (!article) return;
    const coming = [];
    for (const image of article.querySelectorAll('img')) {
      if (image.dataset.src) { image.src = image.dataset.src; coming.push(loaded(image).then(holdStill)); continue; }
      if (image.dataset.problem) { missing(image, image.dataset.problem); continue; }
      const at = image.dataset.path;
      if (!at) continue;
      coming.push(picture(at).then(async result => {
        if (!image.isConnected) return;
        if (result.src) { image.src = result.src; await loaded(image); } else missing(image, result.problem);
        holdStill();
      }));
    }
    holdStill();
    await Promise.all(coming);
    if (mine === ticket) { holdStill(); letGo(); }
  }
  // A program that writes a picture the document shows (dot -Tpng, a plot) has it shown again; a burst of changes is one redraw.
  let redraw = null;
  function changed(event) {
    const gone = [event.path, event.from].filter(Boolean);
    const used = [...(article?.querySelectorAll('[data-path]') ?? [])].map(element => element.dataset.path);
    const touched = event.kind === 'overflow' ? [...pictures.keys(), ...used] : [...pictures.keys(), ...used].filter(at => gone.some(changedPath => isInside(at, changedPath)));
    if (touched.length === 0) return;
    for (const at of touched) pictures.delete(at);
    clearTimeout(redraw);
    redraw = setTimeout(() => { redraw = null; draw(text, path); }, 250);
  }
  onMount(() => model.onFileEvent(changed));
  onDestroy(() => clearTimeout(redraw));

  // ----- links -------------------------------------------------------------------------------------------------------------------

  // The heading an anchor names, as written or in lower case (GitHub's ids are lower case, and a link may not be).
  function heading(anchor) {
    const headings = [...(article?.querySelectorAll('[data-anchor]') ?? [])];
    return headings.find(element => element.dataset.anchor === anchor) ?? headings.find(element => element.dataset.anchor === anchor.toLowerCase());
  }
  function jump(anchor) {
    if (!scroller) return;
    if (anchor === '') { scroller.scrollTop = 0; return; }
    const target = heading(anchor);
    if (!target) { tell(`There is no part called "${anchor}" in ${basename(path)}.`); return; }
    hold = { heading: target };
    led = target;
    holdStill();
    // The keyboard and a screen reader go on from the heading the link led to.
    target.setAttribute('tabindex', '-1');
    target.focus({ preventScroll: true });
  }
  async function go(target) {
    const hash = target.indexOf('#');
    const where = hash < 0 ? target : target.slice(0, hash);
    const anchor = hash < 0 ? '' : target.slice(hash + 1);
    if (where === '' || where === path) { jump(anchor); return; }
    if (where.endsWith('/')) { tell(`That link leads to the folder ${where}: open its files from the file tree.`); return; }
    let entry;
    try {
      const reply = await model.call('fs.list', { path: dirname(where) });
      entry = reply.ok ? (reply.entries ?? []).find(item => item.name === basename(where)) : null;
    } catch {
      tell('The link cannot be followed while the workspace is not connected.');
      return;
    }
    if (!entry) { tell(`That link leads to ${where}, which is not in the workspace.`); return; }
    if (entry.kind === 'dir') { tell(`That link leads to the folder ${where}: open its files from the file tree.`); return; }
    if (anchor && isMarkdownPath(where)) anchors.set(where, anchor);
    onOpen(where);
  }
  const linkOf = event => { const link = event.target?.closest?.('[data-target]'); return link && article?.contains(link) ? link : null; };
  function click(event) {
    const link = linkOf(event);
    if (!link) return;
    event.preventDefault();
    go(link.dataset.target);
  }
  function keydown(event) {
    const link = linkOf(event);
    if (!link || event.key !== 'Enter') return;
    event.preventDefault();
    go(link.dataset.target);
  }
  // Where the document is scrolled is kept as it changes, unless it is holding a place its pictures have not let it reach yet.
  const keep = () => { if (scroller && drawn && hold?.top === undefined) place.top = scroller.scrollTop; };

  export function focus() {
    if (led?.isConnected) led.focus({ preventScroll: true });
    else if (!anchors.has(path)) scroller?.focus(); // else the heading takes it when it is drawn
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard users need a focus stop to scroll the document.) -->
<div class="markdown" role="region" aria-label="{basename(path)} (document)" tabindex="0" bind:this={scroller} onscroll={keep}
  onwheel={moveOn} onpointerdown={moveOn} onkeydown={moveOn} ontouchstart={moveOn}>
  {#if problem}
    <div class="note" role="status"><p>{basename(path)} cannot be shown as a document: {problem}</p><button type="button" onclick={onSource}>Show the source</button></div>
  {:else if drawn && html.trim() === ''}
    <div class="note" role="status"><p>{basename(path)} is empty.</p><button type="button" onclick={onSource}>Show the source to write it</button></div>
  {/if}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (The links inside are focusable and take Enter; the article only passes their events on.) -->
  <article class="doc" bind:this={article} onclick={click} onkeydown={keydown}>{@html html}</article>
</div>

<style>
  .markdown { height: 100%; overflow: auto; background: var(--bg-raised); font-size: calc(var(--text-base) * var(--code-zoom, 1)); }
  .markdown:focus-visible { outline: none; box-shadow: inset 0 0 0 2px var(--focus-halo); }
  .note { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); margin: var(--space-4); color: var(--text-muted); }
  .note p { margin: 0; }
  .note button { margin: 0; }
  /* The document takes the pane's width, all of it: a wider window or pane gives its text and its tables more room (a reference sheet's tables
     want it). A narrower measure is the student's to make, with the pane's splitter. */
  .doc { padding: 1rem 1.5rem 2rem; line-height: 1.6; overflow-wrap: anywhere; }
  .doc :global(> :first-child) { margin-top: 0; }
  .doc :global(h1) { margin: 0 0 .4em; font-size: 1.6em; line-height: 1.2; }
  .doc :global(h2) { margin: 1.3em 0 .45em; padding-bottom: .25em; border-bottom: 1px solid var(--border-subtle); color: var(--action-hover); font-size: 1.15em; }
  .doc :global(h3), .doc :global(h4), .doc :global(h5), .doc :global(h6) { margin: 1.1em 0 .35em; color: var(--action-hover); font-size: 1.02em; }
  .doc :global([data-anchor]:focus) { outline: none; }
  .doc :global([data-anchor]:focus-visible) { outline: 2px solid var(--action-primary); outline-offset: 2px; }
  .doc :global(p), .doc :global(ul), .doc :global(ol) { margin: 0 0 .7em; }
  .doc :global(li + li) { margin-top: var(--space-1); }
  .doc :global(pre) {
    margin: var(--space-3) 0; padding: var(--space-3); overflow: auto; background: var(--bg-primary);
    border: 1px solid var(--border-subtle); border-radius: var(--radius-ctl); font-size: var(--text-sm); line-height: 1.45; overflow-wrap: normal;
  }
  .doc :global(code) { font-family: var(--font-mono); font-size: .92em; }
  .doc :global(:not(pre) > code) { padding: .05rem .35rem; background: var(--bg-secondary); border-radius: var(--radius-sm); -webkit-box-decoration-break: clone; box-decoration-break: clone; }
  /* A table wider than the pane scrolls on its own, and its words are not broken in two. Its code wraps at its spaces, as the text does,
     and a name too long for its column is broken where it must be: kept on one line, code made its columns as wide as their longest
     example, and the text beside it was left a word a line (two panes side by side had it too with the code wrapped at its spaces). */
  .doc :global(table) { display: block; max-width: 100%; margin: var(--space-3) 0; overflow-x: auto; border-collapse: collapse; }
  .doc :global(th), .doc :global(td) { padding: .35rem .7rem; border: 1px solid var(--border-subtle); vertical-align: middle; overflow-wrap: normal; }
  .doc :global(th) { background: var(--bg-secondary); color: var(--text-main); text-align: left; }
  .doc :global(td code) { overflow-wrap: anywhere; }
  .doc :global(th[align="center"]), .doc :global(td[align="center"]) { text-align: center; }
  .doc :global(th[align="right"]), .doc :global(td[align="right"]) { text-align: right; }
  .doc :global(blockquote) { margin: var(--space-3) 0; padding-left: var(--space-3); border-left: 3px solid var(--accent-cyan-soft); color: var(--text-muted); }
  .doc :global(hr) { margin: 1.2em 0; border: 0; border-top: 1px solid var(--border-subtle); }
  .doc :global(img) { display: block; max-width: 100%; height: auto; margin: .75rem auto; background: var(--figure-bg); -webkit-user-drag: none; user-select: none; }
  /* A link of the workspace looks like one and is followed by the page; one to the Internet is text with a dotted line, and its title says where it pointed. */
  .doc :global(a[data-target]) { color: var(--action-primary); text-decoration: underline; text-underline-offset: 2px; cursor: pointer; }
  .doc :global(a[data-target]:hover) { color: var(--action-hover); }
  .doc :global(a[data-target]:focus-visible) { outline: 2px solid var(--action-primary); outline-offset: 1px; border-radius: 2px; }
  .doc :global(.external) { text-decoration: underline dotted; text-underline-offset: 2px; cursor: help; }
  .doc :global(.missing) { display: block; margin: .75rem 0; padding: .5rem .75rem; border: 1px dashed var(--border-subtle); border-radius: var(--radius-ctl); color: var(--text-muted); font-size: var(--text-sm); }
</style>
