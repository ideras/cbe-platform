<script>
  import { onMount, onDestroy, tick, untrack } from 'svelte';
  import { EditorState } from '@codemirror/state';
  import { EditorView } from '@codemirror/view';
  import Icon from '../../../../../shared/theme/Icon.svelte';
  import { editorTheme } from '../editor-theme.js';
  import { basename, dirname } from './paths.js';
  import { ZOOMS, DEFAULT_ZOOM, stepZoom } from './sizes.js';
  import { isSvgPath, looksLikeSvg, svgDataUri } from '../../../../../shared/theme/picture/picture.js';
  import { isMarkdownPath } from './markdown.js';
  import { isImagePath, isNetpbmPath, pictureFromBytes, formatSize } from '../../../../../shared/theme/picture/bytes.js';
  import { access, sizing, sizeTheme, accessConfig } from './editor-store.js';
  import PictureView from '../../../../../shared/theme/picture/PictureView.svelte';
  import ImageView from './ImageView.svelte';
  import MarkdownView from './MarkdownView.svelte';
  import MenuButton from './MenuButton.svelte';
  import RichText from '../RichText.svelte';
  import { INSTRUCTIONS } from './model.js';

  // A pane of the editor: the tabs of the files open in it, and one CodeMirror editor that shows the state of the tab in front. There are
  // one or two panes; what each tab is (its editor state, with its undo history and its cursor, where it was scrolled, and an SVG's picture)
  // is kept in the store the panes share (editor-store.js), so it survives a trip to another tab and a move to the other pane. The editor
  // tells the model when the text changes; the model decides when it is written. Highlighting only, as in the exam's code answers.
  //
  // `tabs` are this pane's, in order, and `allTabs` every open file's (two tabs with the same name say which folder they are in, in whichever
  // pane). `side` is '' with one pane and 'left' or 'right' with two; `used` says this is the pane last used, whose tab in front is marked.
  // `onClose` closes one tab, `onCloseMany` several (the ⋯ menu's Close all, Close others and Close saved), and `onMove` sends one to the
  // other pane; `onDragStart` hears a press on a tab, which may become a drag (tab-drag.js), and `draggedPath` is the tab being dragged. The exam's instructions are a tab too (`instructions`, their HTML): read-only, shown as the exam's text and not in the
  // editor, sized by the pane's A− and A+, and never closed by Close all, Close others or Close saved. `instructionsOpen` says whether they
  // are open in a pane, and `onOpenInstructions` opens them again (an empty pane offers it). A Markdown file is shown as a document, made
  // HTML by `renderMarkdown` (the application's); `onOpenFile` opens the file one of its links leads to. A picture that is not text (a PNG,
  // a JPEG, a PPM in bytes: a tab of state 'picture') is read and shown by ImageView, with nothing in the editor behind it.
  let { model, store, paneId, tabs, allTabs = tabs, activePath, readOnly, side = '', used = true, canMove = false,
    instructions = '', instructionsOpen = true, onOpenInstructions = () => {},
    renderMarkdown = async () => '', onOpenFile = () => {},
    onClose, onCloseMany = () => {}, onMove = () => {}, onDragStart = () => {}, draggedPath = null } = $props();
  let host = $state(null);
  let view;
  // The size of the code is part of the editor's theme, and a change of it is dispatched as a change of the theme. CodeMirror measures its
  // lines (the height it believes each has, which moving the cursor up and down and finding the line under the mouse go by) when its
  // content changes height or its theme changes, and in no other case: a size that came from the page's CSS alone (the toolbar's A− and
  // A+, ours below) left it with the old heights when the code did not fill the editor, and the arrow keys then skipped lines.
  function resize() { view?.dispatch({ effects: sizing.reconfigure(sizeTheme()) }); }
  let shownId = $state(null);
  // With two panes every name says which pane it is in.
  const named = text => (side ? `${text} (${side})` : text);

  const active = $derived(tabs.find(tab => tab.path === activePath) ?? null);
  const showing = $derived(active?.state === 'ready' || active?.state === 'picture');
  let picture = $state(null);
  let imageView = $state(null);
  let documentView = $state(null);
  const label = tab => tab.path === INSTRUCTIONS ? 'Instructions'
    : allTabs.some(other => other.id !== tab.id && basename(other.path) === basename(tab.path)) ? `${basename(tab.path)} (${dirname(tab.path) || '/'})` : basename(tab.path);
  // The instructions: shown while their tab is in front, and kept on the page while it is in this pane, so they stay where they were scrolled.
  const hasInstructions = $derived(tabs.some(tab => tab.path === INSTRUCTIONS));
  const instructionsShown = $derived(activePath === INSTRUCTIONS);
  let reading = $state(null);
  // Where the instructions were scrolled is the store's, so a move to the other pane keeps it too.
  function keepScroll(node) {
    node.scrollTop = store.instructionsScroll ?? 0;
    const keep = () => { if (!node.hidden) store.instructionsScroll = node.scrollTop; };
    node.addEventListener('scroll', keep, { passive: true });
    return { destroy: () => node.removeEventListener('scroll', keep) };
  }
  $effect(() => { if (instructionsShown && reading) untrack(() => { reading.scrollTop = store.instructionsScroll ?? 0; }); });

  // The size of the code text, on top of the application's A− and A+ (which size the whole workspace, files and buttons too): a student
  // who wants bigger code need not make everything else bigger, which would take the room the code needs. Ctrl and + − 0 do it from the
  // keyboard, as in a code editor. Each pane has its own. It is kept while the application runs and is not written anywhere.
  let zoomIndex = $state(DEFAULT_ZOOM);
  const zoom = delta => { zoomIndex = stepZoom(zoomIndex, delta); };
  $effect(() => { zoomIndex; if (view) tick().then(resize); });
  // A click leaves the focus where the student was working (the editor); a key press on the button keeps it on the button.
  const zoomClick = (delta, event) => { zoom(delta); if (event.detail > 0) (instructionsShown ? reading : documentShown ? documentView : view)?.focus(); };

  // The tab in front changes: the pane lets go of the one that was, and shows the state of the one that is (taken from the other pane when
  // the tab was just moved from there).
  let wanted = 0;
  async function show() {
    const ticket = ++wanted;
    const tab = untrack(() => active);
    if (shownId !== null && view) { store.release(shownId, view); shownId = null; }
    if (!tab || tab.state !== 'ready') return;
    await store.ensure(tab);
    if (ticket !== wanted || !view) return;
    view.setState(store.take(tab.id, view));
    const scroll = store.scrolls.get(tab.id);
    view.dispatch({ effects: [access.reconfigure(accessConfig(readOnly)), sizing.reconfigure(sizeTheme()), ...(scroll ? [scroll] : [])] });
    shownId = tab.id;
  }
  // What decides it are the tab's id and state, read through values of their own: `active` is a new object at every snapshot of the model
  // (a save, a tick, a terminal's output), and an effect that read it would redraw the whole editor and lose its scroll each time.
  const activeId = $derived(active?.id ?? null);
  const activeState = $derived(active?.state ?? null);
  // Where the tab going to the back is scrolled is read before the page changes: a tab in front that is not text hides the editor, and a
  // hidden editor has no scroll to read.
  $effect.pre(() => { activeId; activeState; untrack(() => { if (shownId !== null && view && store.mine(shownId, view)) store.scrolls.set(shownId, view.scrollSnapshot()); }); });
  $effect(() => { activeId; activeState; if (view) untrack(show); });

  // An SVG file is shown as its picture, or as its source in the editor (docs/workspace/student-ide.md, "Editor"). The tab is the same
  // tab either way: its text, its saves and its conflicts are the model's, as for any file, and the editor keeps its state (cursor,
  // scroll, undo) behind the picture. Which of the two a tab shows is the student's choice, kept in the store while the tab is open, with
  // where its picture was (its zoom and its scroll), for when the tab comes to the front again: the picture is made anew for it.
  const views = untrack(() => store.views); // the pane keeps the same editor store for its lifetime
  const placeOf = id => { if (!store.pictures.has(id)) store.pictures.set(id, {}); return store.pictures.get(id); };
  // Where the picture a tab read from its file is kept: bound to the tab's id when its view is made (a prop is read when it is used).
  const keepFor = id => entry => store.images.set(id, entry);
  const activeSvg = $derived(activePath !== null && isSvgPath(activePath));
  // A PBM, a PGM or a PPM written as text (P1 to P3) is shown as an SVG is: its picture, or its source in the editor.
  const activeNetpbm = $derived(activePath !== null && isNetpbmPath(activePath));
  const activeMarkdown = $derived(activePath !== null && isMarkdownPath(activePath));
  const activeVersion = $derived(active?.version ?? '');
  const activeSaved = $derived(active?.savedText ?? '');
  const activeDirty = $derived(active?.dirty ?? false);
  const activeView = $derived(activeId === null ? undefined : views.get(activeId));
  // What the picture or the document shows: the editor's text, so that edits not yet saved show too; it is read again when the file changes
  // (a dot that made it again, a reload), when it is saved and when the view changes, and from the tab's primitives only, never at every
  // snapshot.
  const frontText = $derived.by(() => {
    if (!(activeSvg || activeNetpbm || activeMarkdown) || activeState !== 'ready') return '';
    const id = activeId;
    const saved = activeSaved;
    activeVersion; activeDirty; activeView;
    return untrack(() => model.buffers.get(id)?.text() ?? saved);
  });
  const netpbmBytes = $derived(activeNetpbm && /^P[1-6][\s#]/.test(frontText) ? new TextEncoder().encode(frontText) : null);
  const netpbmPicture = $derived(netpbmBytes ? pictureFromBytes(netpbmBytes) : null);
  const pictureLike = $derived(activeSvg ? looksLikeSvg(frontText) : netpbmPicture !== null);
  const pictureAddress = $derived(activeSvg ? (pictureLike ? svgDataUri(frontText) : '') : (netpbmPicture?.src ?? ''));
  const pictureDetails = $derived(netpbmPicture?.src ? `${netpbmPicture.format} · ${formatSize(netpbmBytes.length)}` : '');
  // A file that looks like a picture opens as one, and stays one when it is half written for a moment.
  const pictureShown = $derived((activeSvg || activeNetpbm) && activeState === 'ready' && (activeView === 'picture' || (activeView === undefined && pictureLike)));
  const choosing = $derived((activeSvg || activeNetpbm) && activeState === 'ready' && (pictureLike || activeView === 'picture'));
  // A picture that is not text has no source to show, and nothing in the editor.
  const imageShown = $derived(activeState === 'picture');
  $effect(() => { if (pictureShown && untrack(() => !views.has(activeId))) views.set(activeId, 'picture'); });
  // A Markdown file opens as its document, unless it is empty (a file just made, to be written): that one opens in the editor, and stays
  // there while the student writes it, until they choose Preview.
  const documentShown = $derived(activeMarkdown && activeState === 'ready' && (activeView === 'preview' || (activeView === undefined && frontText.trim() !== '')));
  $effect(() => { if (documentShown && untrack(() => !views.has(activeId))) views.set(activeId, 'preview'); });

  // Showing the other view puts the keyboard in it.
  async function choose(mode) {
    if (activeId === null) return;
    views.set(activeId, mode);
    await tick();
    if (mode === 'picture') picture?.focus(); else if (mode === 'preview') documentView?.focus(); else view?.focus();
  }

  $effect(() => { const locked = readOnly; if (view) view.dispatch({ effects: access.reconfigure(accessConfig(locked)) }); });

  onMount(() => {
    view = new EditorView({ parent: host, state: EditorState.create({ doc: '', extensions: [editorTheme('0'), sizing.of(sizeTheme())] }) });
    store.zooms.set(view, zoom);
    // Where the tab shown is scrolled is kept as it changes: a pane that goes (the other is left alone) is taken off the page before it
    // could be asked, and an editor off the page reads as scrolled to the top.
    view.scrollDOM.addEventListener('scroll', () => { if (shownId !== null && view && store.mine(shownId, view)) store.scrolls.set(shownId, view.scrollSnapshot()); }, { passive: true });
    show();
    window.addEventListener('exam-text-size', resize);
    return () => window.removeEventListener('exam-text-size', resize);
  });
  // A pane that goes (the other one is the only one left) leaves the tab it showed in the store, where it was.
  onDestroy(() => {
    if (!view) return;
    if (shownId !== null) store.release(shownId, view);
    store.zooms.delete(view);
    view.destroy();
    view = null;
  });

  // A row with more tabs than fit scrolls: the one in front is brought into sight when it changes (the row only, never the page).
  let tabRow = $state(null);
  $effect(() => {
    const id = activeId;
    if (id === null || !tabRow) return;
    const tab = tabRow.querySelector(`#file-tab-${id}`)?.getBoundingClientRect();
    if (!tab) return;
    const row = tabRow.getBoundingClientRect();
    if (tab.left < row.left) tabRow.scrollLeft -= row.left - tab.left;
    else if (tab.right > row.right) tabRow.scrollLeft += Math.min(tab.right - row.right, tab.left - row.left);
  });

  // The keyboard goes to what the tab shows: its picture, or the editor. The pane is drawn from the model's snapshots, which come once a
  // frame: a file just opened from the tree is not in it yet. When a picture is in front, or may be about to be, the keyboard goes where
  // the next snapshot puts it (else it would go into an editor about to be hidden behind a picture, and from there to nowhere).
  export function focus() {
    const front = model.panes.find(pane => pane.id === paneId)?.active ?? null;
    if (front === INSTRUCTIONS) { requestAnimationFrame(() => tick().then(() => reading?.focus())); return; }
    if (!pictureShown && !documentShown && !imageShown && !isSvgPath(front ?? '') && !isMarkdownPath(front ?? '') && !isImagePath(front ?? '')) { view?.focus(); return; }
    requestAnimationFrame(() => tick().then(() => {
      if (pictureShown) picture?.focus(); else if (documentShown) documentView?.focus(); else if (imageShown) imageView?.focus(); else view?.focus();
    }));
  }

  // The tab with the keyboard is the one in front (the arrows bring the next one to the front), so Ctrl+W, which the page takes wherever
  // the keyboard is, closes it too.
  function tabKeys(event, index) {
    const move = delta => { event.preventDefault(); const next = tabs[(index + delta + tabs.length) % tabs.length]; if (next) { model.activate(next.path); queueMicrotask(() => document.getElementById(`file-tab-${next.id}`)?.focus()); } };
    if (event.key === 'ArrowRight') move(1);
    else if (event.key === 'ArrowLeft') move(-1);
    else if (event.key === 'Home') { event.preventDefault(); move(-index); }
    else if (event.key === 'End') { event.preventDefault(); move(tabs.length - 1 - index); }
    else if (event.key === 'Delete') { event.preventDefault(); onClose(tabs[index].path); }
  }
  // A press on a tab with the left button may be the start of a drag; one on its × is not.
  function tabPress(event, path) { if (event.button === 0 && !event.target.closest('.close')) onDragStart(event, path); }
  // A middle click closes a tab, as in a browser or a code editor (its press is kept from starting the scroll mode some systems give it).
  const middle = event => event.button === 1;

  // The ⋯ menu: Close all, Close others (all but the one in front) and Close saved (the tabs with no unsaved changes) of this pane, with how
  // many each closes; then, for the tab in front, Move to the other side and Close with its key. Each tab is saved before it closes.
  const shortcut = typeof navigator !== 'undefined' && /Mac/.test(navigator.platform || navigator.userAgent) ? '⌘W' : 'Ctrl+W';
  const files = $derived(tabs.filter(tab => tab.path !== INSTRUCTIONS));
  const others = $derived(files.filter(tab => tab.path !== activePath).map(tab => tab.path));
  const saved = $derived(files.filter(tab => !tab.dirty).map(tab => tab.path));
  const otherSide = $derived(side === 'right' ? 'left' : 'right');
  const tabActions = $derived([
    { label: 'Close all', detail: files.length, disabled: files.length === 0, run: () => onCloseMany(files.map(tab => tab.path)) },
    { label: 'Close others', detail: others.length, disabled: others.length === 0, run: () => onCloseMany(others) },
    { label: 'Close saved', detail: saved.length, disabled: saved.length === 0, run: () => onCloseMany(saved) },
    'separator',
    { label: active ? `Move ${label(active)} to the ${otherSide}` : `Move to the ${otherSide}`, disabled: !active || !canMove, run: () => { if (active) onMove(active.path); } },
    { label: active ? `Close ${label(active)}` : 'Close', detail: shortcut, disabled: !active, run: () => { if (active) onClose(active.path); } },
  ]);
</script>
<section class="editor" class:used aria-label={named('Editor')} style:--code-zoom={ZOOMS[zoomIndex]}>
  <div class="tabbar">
    <!-- A list of tabs is one while it has tabs (an empty one is no tab list); an empty pane says so in its body. -->
    <div class="tabs" bind:this={tabRow} role={tabs.length ? 'tablist' : undefined} aria-label={tabs.length ? named('Open files') : undefined}>
      {#each tabs as tab, index (tab.id)}
        <button type="button" role="tab" class="tab" class:front={tab.path === activePath} id="file-tab-{tab.id}" aria-selected={tab.path === activePath} aria-controls="editor-panel-{paneId}"
          class:instructions={tab.path === INSTRUCTIONS} tabindex={tab.path === activePath ? 0 : -1} title={tab.path === INSTRUCTIONS ? 'Instructions (read-only)' : tab.path}
          class:dragged={tab.path === draggedPath} onclick={() => model.activate(tab.path)} onkeydown={event => tabKeys(event, index)} onpointerdown={event => tabPress(event, tab.path)}
          onmousedown={event => { if (middle(event)) event.preventDefault(); }} onauxclick={event => { if (middle(event)) { event.preventDefault(); onClose(tab.path); } }}>
          {#if tab.path === INSTRUCTIONS}<Icon name="book" size={14} />{/if}{label(tab)}<span class="mark">{#if tab.dirty}<span class="dot" role="img" aria-label="unsaved changes">●</span>{/if}</span>
          <!-- The mouse's ways to close a tab are this and a middle click; the keyboard's are Delete on the tab, Ctrl+W anywhere but a terminal,
               and the ⋯ menu and the button next to the tabs. -->
          <span class="close" aria-hidden="true" onclick={event => { event.stopPropagation(); onClose(tab.path); }}><Icon name="close" size={14} /></span>
        </button>
      {/each}
    </div>
    {#if choosing}
      <div class="views" role="group" aria-label="Show {basename(active.path)} as">
        <button type="button" aria-pressed={pictureShown} onclick={() => choose('picture')}>Picture</button>
        <button type="button" aria-pressed={!pictureShown} onclick={() => choose('source')}>Source</button>
      </div>
    {:else if activeMarkdown && activeState === 'ready'}
      <div class="views" role="group" aria-label="Show {basename(active.path)} as">
        <button type="button" aria-pressed={documentShown} title="The document, as it reads" onclick={() => choose('preview')}>Preview</button>
        <button type="button" aria-pressed={!documentShown} title="The Markdown text, to edit it" onclick={() => choose('source')}>Source</button>
      </div>
    {/if}
    <!-- The names start with what is drawn on the buttons, as WCAG's "label in name" asks (a person who says "A plus" to a voice control must reach it).
         They size the code text, so a picture, which has its own zoom, does not show them. -->
    {#if !pictureShown && !imageShown}
      <div class="zoom" role="group" aria-label={named('Code text size')}>
        <button type="button" aria-label="A− Smaller code text" title="Smaller code text (Ctrl and −)" disabled={zoomIndex === 0} onclick={event => zoomClick(-1, event)}>A−</button>
        <button type="button" aria-label="A+ Larger code text" title="Larger code text (Ctrl and +)" disabled={zoomIndex === ZOOMS.length - 1} onclick={event => zoomClick(1, event)}>A+</button>
      </div>
    {/if}
    <!-- The tab in front goes to the other pane (made when there is one); with one pane and one tab there is nowhere to send it. -->
    <button type="button" class="move" aria-label={named('Move to the other side')} title={active ? `Move ${label(active)} to the ${otherSide}` : 'Move a tab to the other side'}
      disabled={!active || !canMove} onclick={() => { if (active) onMove(active.path); }}><Icon name="split" size={16} /></button>
    <MenuButton label={named('Tab actions')} items={tabActions} disabled={tabs.length === 0} />
    {#if active}<button type="button" class="close-active" aria-label="Close {label(active)}" title="Close this file ({shortcut})" onclick={() => onClose(active.path)}><Icon name="close" size={14} /></button>{/if}
  </div>
  <div class="panel" id="editor-panel-{paneId}" role="tabpanel" aria-labelledby={active ? `file-tab-${active.id}` : undefined}>
    {#if active?.conflict}
      <div class="notice conflict" role="alert">
        <span>{#if active.conflict.content === null}<strong>{basename(active.path)}</strong> changed in the terminal and cannot be shown here.{:else}This file changed in the terminal.{/if} Reload it, or keep yours?</span>
        <span class="choices">
          <button type="button" class="primary" onclick={() => model.resolveConflict(active.path, 'keep')} disabled={readOnly}>Keep yours</button>
          <button type="button" onclick={() => model.resolveConflict(active.path, 'reload')} disabled={active.conflict.content === null || readOnly}>Reload</button>
        </span>
      </div>
    {:else if active?.missing && active.state === 'ready'}
      <div class="notice" role="status">This file no longer exists. Your text is kept: save it (Ctrl+S) to put the file back.</div>
    {/if}
    <!-- The picture and the editor lie one over the other, and the one not shown keeps its place (the editor its scroll, the picture its zoom),
         out of sight and out of reach. -->
    <div class="stage" hidden={!showing}>
      <div class="host" class:behind={pictureShown || documentShown || imageShown} bind:this={host}></div>
      {#if choosing || pictureShown}
        {#key activeId}
          <div class="front" class:behind={!pictureShown}><PictureView bind:this={picture} name={basename(activePath)} address={pictureAddress} details={pictureDetails}
            place={placeOf(activeId)} onSource={() => choose('source')} pixels={activeNetpbm} options={store.pictureOptions} /></div>
        {/key}
      {/if}
      {#if imageShown}
        {#key activeId}
          <div class="front"><ImageView bind:this={imageView} {model} path={activePath} change={active.change} name={basename(activePath)} place={placeOf(activeId)}
            kept={store.images.get(activeId)} keep={keepFor(activeId)} options={store.pictureOptions} /></div>
        {/key}
      {/if}
      {#if documentShown}
        {#key activeId}
          <div class="front"><MarkdownView bind:this={documentView} {model} path={activePath} text={frontText} render={renderMarkdown} place={placeOf(activeId)}
            anchors={store.anchors} onOpen={onOpenFile} onSource={() => choose('source')} /></div>
        {/key}
      {/if}
    </div>
    {#if active && active.state === 'loading'}<p class="message" role="status">Opening {basename(active.path)}…</p>{/if}
    {#if active && ['binary', 'toolarge', 'error'].includes(active.state)}<p class="message" role="status">{active.message}</p>{/if}
    {#if hasInstructions}
      <!-- The exam's instructions: its own text, read-only, sized by the pane's A− and A+. -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard users need a focus stop to scroll the read-only instructions.) -->
      <div class="reading" role="region" aria-label="Instructions" tabindex="0" hidden={!instructionsShown} bind:this={reading} use:keepScroll>
        <p class="read-only"><Icon name="book" size={13} /><strong>Instructions</strong> · read-only, part of the exam</p>
        <article class="doc"><RichText html={instructions} /></article>
      </div>
    {/if}
    {#if !active}
      <div class="empty">
        <p class="message">No file open. Open one from the file tree; changes are saved as you type.</p>
        {#if instructions && !instructionsOpen}<button type="button" onclick={onOpenInstructions}><Icon name="book" size={15} />Open the instructions</button>{/if}
      </div>
    {/if}
  </div>
</section>
<style>
  /* The column is the pane's width, never more: a row of many tabs would else widen it past the pane, and cut off the buttons after it. */
  .editor { display: grid; grid-template-columns: minmax(0, 1fr); grid-template-rows: auto minmax(0, 1fr); min-height: 0; min-width: 0; background: var(--bg-raised); border: 1px solid var(--border-subtle); border-radius: var(--radius-ctl); overflow: hidden; }
  .tabbar { display: flex; align-items: stretch; background: var(--bg-secondary); border-bottom: 1px solid var(--border-subtle); min-height: 2.1rem; }
  .tabs { display: flex; flex: 1 1 auto; align-items: stretch; gap: 1px; min-width: 0; overflow-x: auto; }
  .tab { display: inline-flex; align-items: center; flex: none; gap: .25rem; margin: 0; padding: .35rem .5rem .35rem .7rem; border: 0; border-bottom: 3px solid var(--transparent); border-radius: 0; background: var(--bg-secondary); box-shadow: none; color: var(--text-main); font-family: var(--font-mono); font-size: var(--text-sm); }
  .tab.front { background: var(--bg-raised); border-bottom-color: var(--action-primary); font-weight: 700; }
  .tab.dragged { opacity: .45; }
  .zoom, .views { display: flex; flex: none; align-items: stretch; }
  .views { border-left: 1px solid var(--border-subtle); border-right: 1px solid var(--border-subtle); }
  .views button[aria-pressed="true"] { background: var(--bg-raised); box-shadow: inset 0 -3px 0 var(--action-primary); }
  .zoom button, .views button { margin: 0; padding: .25rem .5rem; border: 0; border-radius: 0; background: var(--transparent); box-shadow: none; color: var(--text-main); font-size: var(--text-sm); font-weight: 700; }
  .zoom button:disabled { opacity: .45; }
  .zoom button:focus-visible, .views button:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -2px; }
  .tab:focus-visible, .close-active:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -2px; }
  .close { display: inline-flex; padding: .1rem; border-radius: 4px; color: var(--text-muted); }
  .close:hover { color: var(--alert-text); background: var(--hover-fill); }
  .close-active, .move { flex: none; margin: 0; border: 0; border-radius: 0; background: var(--transparent); box-shadow: none; color: var(--text-main); }
  .move { display: inline-flex; align-items: center; padding: .25rem .45rem; }
  .move:disabled { opacity: .45; }
  .move:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -2px; }
  /* With two panes, the tab in front of the pane not in use is marked in grey: the blue one is where the keyboard and the next file go. */
  .editor:not(.used) .tab.front { border-bottom-color: var(--text-muted); }
  .dot { color: var(--warn-text); font-size: .7em; }
  /* The place of the dot is kept when there is none, so the tab does not widen and move the ones after it at every edit and every save. */
  .mark { display: inline-block; width: .8em; text-align: center; }
  .panel { position: relative; display: flex; flex-direction: column; min-height: 0; }
  .stage { position: relative; flex: 1 1 0; min-height: 0; display: grid; grid-template: minmax(0, 1fr) / minmax(0, 1fr); }
  .stage[hidden] { display: none; }
  .stage > * { grid-area: 1 / 1; min-height: 0; min-width: 0; }
  .host { overflow: hidden; }
  .behind { visibility: hidden; }
  .host :global(.cm-editor) { height: 100%; }
  .host:focus-within { box-shadow: inset 0 0 0 2px var(--focus-halo); }
  .notice { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--space-2); padding: .45rem .75rem; background: var(--warn-fill); color: var(--warn-text); border-bottom: 1px solid var(--border-subtle); font-size: var(--text-sm); }
  .notice.conflict { background: var(--alert-fill); color: var(--alert-text); }
  .choices { display: flex; gap: var(--space-1); }
  .choices button { margin: 0; }
  .message { margin: 0; padding: var(--space-4); color: var(--text-muted); }
  .empty { display: grid; justify-items: start; gap: var(--space-2); padding-bottom: var(--space-4); }
  .empty button { display: inline-flex; align-items: center; gap: .35rem; margin: 0 var(--space-4); }
  .tab.instructions { color: var(--action-hover); }
  .tab :global(svg) { flex: none; }
  /* The instructions read as a document: a line that says they are read-only stays at the top while they scroll. */
  .reading { flex: 1 1 0; min-height: 0; overflow: auto; font-size: calc(var(--text-base) * var(--code-zoom, 1)); }
  .reading[hidden] { display: none; }
  .reading:focus-visible { outline: none; box-shadow: inset 0 0 0 2px var(--focus-halo); }
  .read-only { position: sticky; top: 0; z-index: 1; display: flex; align-items: center; gap: .4rem; margin: 0; padding: .35rem 1rem; background: var(--bg-primary); border-bottom: 1px solid var(--border-subtle); color: var(--text-muted); font-size: var(--text-xs); }
  .read-only strong { color: var(--action-primary); }
  /* The instructions take the pane's width, as a document does (MarkdownView): a wider window gives their text and tables more room. */
  .doc { padding: 1rem 1.5rem 2rem; line-height: 1.6; }
  .doc :global(h1) { margin: 0 0 .4em; font-size: 1.6em; line-height: 1.2; }
  .doc :global(h2) { margin: 1.3em 0 .45em; padding-bottom: .25em; border-bottom: 1px solid var(--border-subtle); color: var(--action-hover); font-size: 1.15em; }
  .doc :global(h3) { margin: 1.1em 0 .35em; color: var(--action-hover); font-size: 1.02em; }
  .doc :global(p), .doc :global(ul), .doc :global(ol) { margin: 0 0 .7em; }
  /* A table wider than the pane scrolls on its own, and its words are not broken in two. Its code wraps at its spaces, as the text does,
     and a name too long for its column is broken where it must be: kept on one line, code made its columns as wide as their longest
     example, and the text beside it was left a word a line (two panes side by side had it too with the code wrapped at its spaces). */
  .doc :global(table) { display: block; max-width: 100%; overflow-x: auto; }
  .doc :global(th), .doc :global(td) { overflow-wrap: normal; }
  .doc :global(td code) { overflow-wrap: anywhere; }
  .doc :global(:not(pre) > code) { -webkit-box-decoration-break: clone; box-decoration-break: clone; }
</style>
