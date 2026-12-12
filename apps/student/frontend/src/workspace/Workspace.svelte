<script>
  import { onMount, tick, untrack } from 'svelte';
  import Icon from '../../../../../shared/theme/Icon.svelte';
  import ConfirmDialog from '../ConfirmDialog.svelte';
  import EditorPane from './EditorPane.svelte';
  import FileTree from './FileTree.svelte';
  import NameDialog from './NameDialog.svelte';
  import TerminalPane from './TerminalPane.svelte';
  import TodoPanel from './TodoPanel.svelte';
  import { WorkspaceModel, INSTRUCTIONS } from './model.js';
  import { EditorStore } from './editor-store.js';
  import { PasteGuard, guardWindow } from './paste-guard.js';
  import { startTabDrag } from './tab-drag.js';
  import { terminalClipboard } from './terminal-clipboard.js';
  import { makeTransport, decodeOutput } from './transport.js';
  import { basename, dirname } from './paths.js';
  import { MIN_PANE, MAX_PANE, DEFAULT_PANE, PANE_STEP } from './sizes.js';
  import { MIN_SHARE, MAX_SHARE, DEFAULT_SHARE, SHARE_STEP, MIN_SIDE, MAX_SIDE, SIDE_STEP, MIN_TODO, MAX_TODO, DEFAULT_TODO, TODO_STEP } from './sizes.js';

  // The student's workspace: the instructions (a tab of the editor), the TODO list and the files in the left column, the editor's panes,
  // the terminals, and what the connection is doing. The
  // application's Go side holds the connection; this page shows what the model (model.js) makes of it and tells it what the student
  // does. `workspace` is the application's view of it, `api` the application's calls, `notify` posts a toast, and `onStatus` hears the
  // connection and the saves, which the application tells in its toolbar (the room below is the editor's).
  let { api, workspace, notify, onFinish, finishing = false, onStatus = () => {} } = $props();
  // Many changes in a burst (a build writing files) are drawn once: `queued` says a drawing is coming (schedule, below).
  let queued = false;
  const model = new WorkspaceModel({
    transport: untrack(() => makeTransport(api)), // one transport for the lifetime of the model
    notify: note => notify(note),
    onChange: () => schedule(),
  });
  // The exam starts with its instructions in front, across the editor: the first file opened goes beside them (model.openFile).
  if (untrack(() => workspace.instructions)) model.openInstructions();
  let snap = $state(model.snapshot());
  function schedule() {
    if (queued) return;
    queued = true;
    requestAnimationFrame(() => { queued = false; snap = model.snapshot(); });
  }
  // What the editor's panes share about the open files (editor-store.js), and each pane's component, by the pane's id.
  const store = new EditorStore(model);
  const editors = $state({});
  // The keyboard goes to the editor of a pane (the one last used, by default). A pane just made is drawn at the next snapshot: it is waited for.
  async function focusEditor(index = model.activePane) {
    const pane = () => editors[model.panes[index]?.id];
    if (!pane()) { await new Promise(resolve => requestAnimationFrame(resolve)); await tick(); }
    pane()?.focus();
  }
  let tree;
  let panes;
  // The workspace fills the window below whatever the page puts above it (the toolbar, the notices), so it measures where it starts.
  function measure() {
    if (!panes) return;
    panes.style.setProperty('--ide-top', `${panes.getBoundingClientRect().top + window.scrollY}px`);
  }
  let naming = $state(null); // { kind: 'file' | 'folder' | 'rename', folder, path }
  let deleting = $state(null); // the path to confirm
  let submitting = $state(false);
  let confirmingFinish = $state(false);
  let finishWorking = $state(false);
  let blockedAt = 0;
  // Pastes and drops from outside the exam are stopped (paste-guard.js), and the instructor is told that it happened. The terminals' Ctrl+Shift+V goes through the same guard.
  const guard = new PasteGuard();
  function blocked(kind, detail) {
    model.reportPaste(detail);
    // One notice for a burst of attempts.
    if (Date.now() - blockedAt < 3000) return;
    blockedAt = Date.now();
    notify({ kind: 'warning', key: 'paste-blocked', text: kind === 'drop' ? 'Dropping files or text from outside the exam is not allowed.' : 'Pasting text from outside the exam is not allowed. You can copy and paste between your files and terminals.' });
  }
  const clipboard = terminalClipboard({ guard, blocked, read: () => api.ReadClipboard(), write: text => api.WriteClipboard(text) });

  // What the application says about the connection, on every snapshot of it.
  $effect(() => { const view = workspace; untrack(() => model.setView(view)); });
  // What the toolbar tells, handed over when one of its parts changes (the values are compared one by one, so a burst of file changes is not).
  const connection = $derived(snap.connection);
  const unsaved = $derived(snap.unsaved);
  const lastSave = $derived(snap.lastSave);
  const lastSnapshotAt = $derived(workspace.status?.last_snapshot_at ?? null);
  const restarts = $derived(workspace.status?.agent_restarts ?? 0);
  $effect(() => { const status = { connection, unsaved, lastSave, lastSnapshotAt, restarts }; untrack(() => onStatus(status)); });

  // The terminals take room only while there is one to show. `terminalWanted` is the student's wish (what Run, Check and the Terminal
  // button say, and Hide takes back); the panel is there when it is wanted and a terminal exists. Hiding keeps the terminals running.
  let terminalWanted = $state(false);
  const terminalVisible = $derived(terminalWanted && snap.terminals.length > 0);
  let focusWhenShown = false;
  $effect(() => { if (terminalVisible && focusWhenShown) { focusWhenShown = false; tick().then(() => focusPane('terminal')); } });
  // A panel that goes away with the focus in it leaves the focus nowhere: it goes to the editor.
  let wasVisible = false;
  $effect(() => {
    const visible = terminalVisible;
    if (wasVisible && !visible) queueMicrotask(() => { if (!document.activeElement || document.activeElement === document.body) focusEditor(); });
    wasVisible = visible;
  });
  // The splitter between the editor and the terminals: dragged with the pointer, or moved with the arrow keys when it has the focus. The share it
  // sets is of the room from the top of the editor to the bottom of the terminals, kept in the model so that hiding the terminals and showing them
  // again leaves it where it was.
  let editorBox; // the editors' row: one pane, or two side by side
  let terminalBox;
  let dragging = $state(false);
  function startDrag(event) {
    if (event.button !== 0) return;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    dragging = true;
  }
  function drag(event) {
    if (!dragging || !editorBox || !terminalBox) return;
    const top = editorBox.getBoundingClientRect().top;
    const bottom = terminalBox.getBoundingClientRect().bottom;
    if (bottom > top) model.setTerminalShare((bottom - event.clientY) / (bottom - top));
  }
  function endDrag() { dragging = false; }
  function splitterKeys(event) {
    const moves = { ArrowUp: SHARE_STEP, ArrowDown: -SHARE_STEP, PageUp: 3 * SHARE_STEP, PageDown: -3 * SHARE_STEP };
    if (event.key in moves) model.setTerminalShare(model.terminalShare + moves[event.key]);
    else if (event.key === 'Home') model.setTerminalShare(MAX_SHARE);
    else if (event.key === 'End') model.setTerminalShare(MIN_SHARE);
    else if (event.key === 'Enter') model.setTerminalShare(DEFAULT_SHARE);
    else return;
    event.preventDefault();
  }

  // The left column has two splitters, as the terminals have one: the one at its right edge gives it more or less of the width, and the one
  // between the TODO list and the files sets the most of the height the list takes (a short list takes only its own room). Their keys are the
  // terminals' splitter's: the arrows a step, Page Up and Page Down three, Home and End the ends, Enter the usual size.
  let panesBox;
  let sideBox;
  let todoBox = $state(null);
  let panesWidth = $state(0);
  let sideWidth = $state(0);
  // Until the student moves it, the column is at its usual width, whose share is measured.
  const sideNow = $derived(snap.sideShare ?? (panesWidth > 0 ? sideWidth / panesWidth : MIN_SIDE));
  let sideDragging = $state(false);
  let todoDragging = $state(false);
  function startSplit(event) {
    if (event.button !== 0) return false;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    return true;
  }
  function sideDrag(event) {
    if (!sideDragging || !panesBox) return;
    const box = panesBox.getBoundingClientRect();
    if (box.width > 0) model.setSideShare((event.clientX - box.left) / box.width);
  }
  function todoDrag(event) {
    if (!todoDragging || !sideBox || !todoBox) return;
    const height = sideBox.getBoundingClientRect().height;
    if (height > 0) model.setTodoShare((event.clientY - todoBox.getBoundingClientRect().top) / height);
  }
  // A key moves from what the model has now: the snapshot the page draws is a frame behind, and keys repeat faster than that.
  function sideKeys(event) {
    const moves = { ArrowRight: SIDE_STEP, ArrowLeft: -SIDE_STEP, PageUp: 3 * SIDE_STEP, PageDown: -3 * SIDE_STEP };
    const now = model.sideShare ?? (panesWidth > 0 ? sideWidth / panesWidth : MIN_SIDE);
    if (event.key in moves) model.setSideShare(now + moves[event.key]);
    else if (event.key === 'Home') model.setSideShare(MAX_SIDE);
    else if (event.key === 'End') model.setSideShare(MIN_SIDE);
    else if (event.key === 'Enter') model.setSideShare(null);
    else return;
    event.preventDefault();
  }
  function todoKeys(event) {
    // Up moves the splitter up, which gives the TODO list less room.
    const moves = { ArrowDown: TODO_STEP, ArrowUp: -TODO_STEP, PageDown: 3 * TODO_STEP, PageUp: -3 * TODO_STEP };
    if (event.key in moves) model.setTodoShare(model.todoShare + moves[event.key]);
    else if (event.key === 'Home') model.setTodoShare(MAX_TODO);
    else if (event.key === 'End') model.setTodoShare(MIN_TODO);
    else if (event.key === 'Enter') model.setTodoShare(DEFAULT_TODO);
    else return;
    event.preventDefault();
  }
  // The instructions' entry at the top of the column: where the instructions are, and a click that brings them to the front (or opens them
  // again, when they were closed).
  const instructionsPane = $derived(snap.panes.findIndex(pane => pane.items.includes(INSTRUCTIONS)));
  const instructionsFront = $derived(instructionsPane >= 0 && snap.panes[instructionsPane].active === INSTRUCTIONS);
  const instructionsWhere = $derived(instructionsPane < 0 ? 'Closed · click to open them again' : !instructionsFront ? 'Open · behind a file'
    : snap.panes.length > 1 ? `In front · ${instructionsPane === 0 ? 'left' : 'right'}` : 'In front');
  function showInstructions() { model.openInstructions(); focusEditor(model.paneOf(INSTRUCTIONS)); }
  // The instructions' tab, in the list of a pane's tabs.
  const instructionsTab = { id: 'instructions', path: INSTRUCTIONS, state: 'instructions', dirty: false };
  // The column's width and the share of its height go to the CSS as fractions (the editor keeps at least 24rem, the column 15rem).
  const sideColumns = $derived(snap.sideShare === null ? null
    : `minmax(15rem, ${Math.round(snap.sideShare * 1000)}fr) minmax(24rem, ${Math.round((1 - snap.sideShare) * 1000)}fr)`);

  // An editor tab held with the mouse goes to another place among the tabs, or to the other side (tab-drag.js). While it is held, its name
  // follows the pointer and a mark says where it would go.
  let tabDrag = $state(null); // { path, name, point, mark }
  let endTabDrag = null;
  function dragStart(event, from, path) {
    endTabDrag?.();
    const name = path === INSTRUCTIONS ? 'Instructions' : basename(path);
    endTabDrag = startTabDrag(event, {
      root: editorBox, from,
      onMove: (point, target) => { tabDrag = { path, name, point, mark: target?.mark ?? null }; },
      onDrop: target => { model.dragTab(path, target.pane, model.panes[target.pane]?.items[target.at] ?? null); focusEditor(); },
      onEnd: () => { tabDrag = null; },
    });
  }
  // The splitter between the two panes of the editor, as the others: the arrows a step, Page Up and Page Down three, Home and End the ends,
  // Enter (or a double click) half and half. Each pane keeps at least 16rem.
  let paneDragging = $state(false);
  function paneDrag(event) {
    if (!paneDragging || !editorBox) return;
    const box = editorBox.getBoundingClientRect();
    if (box.width > 0) model.setPaneShare((event.clientX - box.left) / box.width);
  }
  function paneKeys(event) {
    const moves = { ArrowRight: PANE_STEP, ArrowLeft: -PANE_STEP, PageUp: 3 * PANE_STEP, PageDown: -3 * PANE_STEP };
    if (event.key in moves) model.setPaneShare(model.paneShare + moves[event.key]);
    else if (event.key === 'Home') model.setPaneShare(MAX_PANE);
    else if (event.key === 'End') model.setPaneShare(MIN_PANE);
    else if (event.key === 'Enter') model.setPaneShare(DEFAULT_PANE);
    else return;
    event.preventDefault();
  }
  const twoPanes = $derived(snap.panes.length > 1);
  const paneColumns = $derived(twoPanes ? `minmax(16rem, ${Math.round(snap.paneShare * 1000)}fr) minmax(16rem, ${Math.round((1 - snap.paneShare) * 1000)}fr)` : 'minmax(0, 1fr)');
  const tabsByPath = $derived(new Map(snap.tabs.map(tab => [tab.path, tab])));
  // The tree's marks: where each open file is, and which have changes not saved yet.
  const openIn = $derived(new Map(snap.panes.flatMap((pane, index) => pane.items.map(path => [path, twoPanes ? (index === 0 ? 'left' : 'right') : 'open']))));
  const unsavedPaths = $derived(new Set(snap.tabs.filter(tab => tab.dirty).map(tab => tab.path)));
  // What the store keeps are the tabs that exist, and a new editor state is read-only while the workspace is.
  $effect(() => { const ids = new Set(snap.tabs.map(tab => tab.id)); untrack(() => store.prune(ids)); });
  $effect(() => { store.readOnly = disabled; });

  function hideTerminal() { terminalWanted = false; focusEditor(); }
  async function toggleTerminal() {
    if (terminalVisible) { hideTerminal(); return; }
    terminalWanted = true; focusWhenShown = true;
    if (snap.terminals.length === 0) await model.openTerminal();
  }
  function run(which) { terminalWanted = true; model.run(which); }

  onMount(() => {
    model.setTodoState(workspace.done ?? {});
    const stopOutput = api.OnWorkspaceOutput(event => model.output(event.term, decodeOutput(event.data)));
    const stopMessage = api.OnWorkspaceMessage(text => { try { model.handleMessage(JSON.parse(text)); } catch { /* not a message of ours */ } });
    const stopGuard = guardWindow(window, guard, blocked);
    window.addEventListener('keydown', keys, true);
    window.addEventListener('beforeunload', warn);
    window.addEventListener('resize', measure);
    measure();
    const measuring = setInterval(measure, 500);
    return () => { endTabDrag?.(); clearInterval(measuring); window.removeEventListener('resize', measure); onStatus(null); stopOutput?.(); stopMessage?.(); stopGuard(); window.removeEventListener('keydown', keys, true); window.removeEventListener('beforeunload', warn); model.close(); };
  });
  const warn = event => { if (model.snapshot().unsaved) { event.preventDefault(); event.returnValue = ''; } };

  // The panes F6 goes round: the editor is one stop for each of its panes.
  const order = ['todo', 'tree', 'editor-0', 'editor-1', 'terminal'];
  function focusPane(name) {
    const node = panes?.querySelector(`[data-pane="${name}"]`);
    if (name.startsWith('editor-')) { focusEditor(Number(name.slice('editor-'.length))); return; }
    (node?.querySelector('[tabindex="0"], input:not(:disabled), button:not(:disabled)') ?? node)?.focus?.();
    if (name === 'terminal') node?.querySelector('textarea')?.focus();
  }
  // Ctrl+W (Cmd+W on a Mac) closes the file in front, wherever the keyboard is, as in a code editor; a key held down closes one file, not
  // every file. Not in a terminal, where Ctrl+W is the program's (bash deletes a word with it, nano searches): the first time it is pressed
  // there the student is told how to close a file. Not while a dialog is open, or while the workspace is hidden behind the lock screen.
  let toldTerminalClose = false;
  function closeKey(event) {
    if (event.target.closest?.('dialog') || !panes || panes.closest('[hidden]')) return;
    if (event.target.closest?.('.xterm')) {
      if (toldTerminalClose) return;
      toldTerminalClose = true;
      notify({ kind: 'info', key: 'close-in-terminal', text: event.metaKey
        ? 'Cmd+W does not close files from a terminal. To close the file in front, leave the terminal first (F6).'
        : 'In a terminal, Ctrl+W belongs to the program (bash deletes a word, nano searches). To close the file in front, leave the terminal first (F6).' });
      return;
    }
    event.preventDefault();
    if (event.repeat || !model.activePath) return;
    const inEditor = event.target.closest?.('[data-pane^="editor-"]');
    model.closeTab(model.activePath).then(closed => { if (closed && inEditor && model.activePath) focusEditor(); });
  }
  // The left column can be put away, to give the editor and the instructions the whole width: Ctrl+B (Cmd+B on a Mac) with the keyboard in
  // one of them, as in VSCode, or the button at the start of the toolbar. It is not kept: the workspace opens with the column. On a Mac
  // only Cmd: Ctrl+B is the editor's there (it moves the cursor back).
  const mac = typeof navigator !== 'undefined' && /Mac/.test(navigator.platform || navigator.userAgent);
  const sideKeyName = mac ? '⌘B' : 'Ctrl+B';
  let sideHidden = $state(false);
  let toldSideHidden = false;
  let toldTerminalSide = false;
  function toggleSide() {
    sideHidden = !sideHidden;
    if (!sideHidden || toldSideHidden) return;
    toldSideHidden = true;
    notify({ kind: 'info', key: 'sidebar', text: `The sidebar is hidden. Bring it back with ${sideKeyName} or the yellow button at the start of the toolbar.` });
  }
  // A click on the button leaves the keyboard in the editor, where Ctrl+B works; a key press on it keeps the keyboard on the button.
  function sideClick(event) { toggleSide(); if (event.detail > 0) focusEditor(); }
  // In a terminal the key is the program's (bash moves back with it, tmux takes it first): the student is told once. Anywhere else but the
  // editor's panes (and the button itself) it only says where it works.
  function sideShortcut(event) {
    if (event.target.closest?.('dialog') || !panes || panes.closest('[hidden]')) return;
    if (event.target.closest?.('.xterm')) {
      if (toldTerminalSide) return;
      toldTerminalSide = true;
      notify({ kind: 'info', key: 'sidebar', text: `In a terminal, ${sideKeyName} belongs to the program. To hide or show the sidebar, leave the terminal first (F6).` });
      return;
    }
    event.preventDefault();
    if (event.repeat) return;
    if (event.target.closest?.('[data-pane^="editor-"], [data-side-toggle]')) toggleSide();
    else notify({ kind: 'info', key: 'sidebar', text: `${sideKeyName} hides and shows the sidebar with the cursor in the editor or the instructions. Press F6 to go there.` });
  }
  // The keys of the panes, as in a code editor: Ctrl+1 and Ctrl+2 (Cmd on a Mac) put the keyboard in the left or the right pane, and
  // Ctrl+Page Up and Ctrl+Page Down bring the previous or the next tab of the pane last used to the front. Not in a terminal, whose
  // programs may want them, and not behind a dialog.
  function paneKey(event) {
    if (event.target.closest?.('.xterm') || event.target.closest?.('dialog') || !panes || panes.closest('[hidden]')) return;
    event.preventDefault();
    if (event.key === 'PageUp' || event.key === 'PageDown') {
      model.cycleTab(event.key === 'PageDown' ? 1 : -1);
      if (event.target.closest?.('[data-pane^="editor-"]')) focusEditor();
      return;
    }
    const index = Number(event.key) - 1;
    if (index < model.panes.length) { model.usePane(index); focusEditor(index); }
    else notify({ kind: 'info', key: 'no-right-pane', text: 'There is one pane. To open a file on the other side, Alt+click it in the files (or Ctrl+Enter), or move a tab with ⫿.' });
  }
  function keys(event) {
    const plain = (event.ctrlKey || event.metaKey) && !event.shiftKey && !event.altKey;
    if (plain && event.key.toLowerCase() === 's') {
      // Ctrl+S saves. In a terminal it is flow control, which a shell program may want: the terminal keeps it.
      if (event.target.closest?.('.xterm')) return;
      event.preventDefault();
      model.saveAll().then(ok => { if (!ok) notify({ kind: 'warning', key: 'save-all', text: 'Some changes could not be saved yet.' }); });
    } else if (plain && event.key.toLowerCase() === 'w') {
      closeKey(event);
    } else if (plain && event.key.toLowerCase() === 'b' && event.metaKey === mac) {
      sideShortcut(event);
    } else if (plain && ['1', '2', 'PageUp', 'PageDown'].includes(event.key)) {
      paneKey(event);
    } else if (event.key === 'F6') {
      event.preventDefault();
      // A hidden terminal panel or left column is not a stop.
      const stops = order.filter(name => (name !== 'terminal' || terminalVisible) && (name !== 'editor-1' || model.panes.length > 1) && (!sideHidden || (name !== 'todo' && name !== 'tree')));
      const here = stops.findIndex(name => event.target.closest?.(`[data-pane="${name}"]`));
      focusPane(stops[(here + (event.shiftKey ? stops.length - 1 : 1)) % stops.length]);
    }
  }

  async function open(path, side = false) { await model.openFile(path, { side }); focusEditor(); }
  async function create(name) {
    const { kind, folder, path } = naming;
    const problem = kind === 'rename' ? await model.rename(path, name) : kind === 'folder' ? await model.createFolder(folder, name) : await model.createFile(folder, name);
    if (!problem) naming = null;
    return problem;
  }
  async function confirmDelete() {
    const path = deleting;
    const problem = await model.remove(path);
    deleting = null;
    if (problem) notify({ kind: 'error', key: 'delete', text: `${basename(path)} could not be deleted: ${problem}` });
  }
  async function submit() {
    if (submitting) return;
    submitting = true;
    try {
      if (await model.submit()) notify({ kind: 'info', key: 'submitted', text: 'Your work was saved. You can keep working: what is in your workspace is submitted automatically when you finish the exam or your time ends.' });
    } finally { submitting = false; }
  }
  // Finishing the exam is final, so it is asked about first. Once it is confirmed the files are saved and a copy is submitted (if either
  // cannot be done the exam is not finished, and the student is told why), and then the application ends the session.
  async function finish() {
    if (finishWorking) return;
    finishWorking = true;
    try {
      if (!(await model.saveAll())) {
        confirmingFinish = false;
        notify({ kind: 'error', key: 'finish', text: 'Some changes could not be saved, so the exam was not finished. Resolve the file marked as changed or unsaved, then finish again.' });
        return;
      }
      // The copy is made by the server when the session ends anyway; this one is the student's own, made now, with the files they see.
      await model.submit();
      confirmingFinish = false;
      await onFinish();
    } finally { finishWorking = false; }
  }
  const clock = value => new Date(value).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  const banner = $derived.by(() => {
    if (finishing) return { text: 'Finishing your exam… waiting for the server to confirm. Nothing can be changed now.', kind: 'pending' };
    switch (snap.connection) {
      case 'connecting': return { text: 'Connecting to your workspace…', kind: 'pending' };
      case 'reconnecting': return { text: 'Reconnecting… The editors and terminals are read-only until the connection is back. What you typed is kept and will be saved then.', kind: 'warning' };
      case 'locked': return { text: snap.note || 'Your exam is locked. Call your instructor.', kind: 'danger' };
      case 'replaced': return { text: snap.note, kind: 'warning', retry: true };
      case 'ended': case 'closed': return { text: snap.note || 'The workspace is closed.', kind: 'danger' };
      case 'idle': return { text: 'The workspace is not connected.', kind: 'warning' };
      default:
        // Connected, and the server says what the container is doing.
        if (workspace.status?.state === 'preparing' || workspace.status?.state === 'restarting') return { text: 'Your workspace is starting… This takes a few seconds.', kind: 'pending' };
        if (workspace.status?.state === 'failed') return { text: 'Your workspace could not be prepared. Call your instructor.', kind: 'danger' };
        return null;
    }
  });
  const disabled = $derived(snap.readOnly || finishing);
  const ticked = $derived(workspace.todos.filter(item => snap.todo[item.id]).length);
  const confirmName = $derived(deleting ? basename(deleting) : '');
  const deletingFolder = $derived(deleting ? snap.folders.get(dirname(deleting))?.entries.find(entry => entry.name === basename(deleting))?.kind === 'dir' : false);
</script>
<div class="ide" class:dragging-tab={tabDrag} bind:this={panes}>
  {#if banner}
    <p class="banner {banner.kind}" role="status">
      <Icon name={banner.kind === 'pending' ? 'refresh' : 'warning'} size={18} /><span>{banner.text}</span>
      {#if banner.retry}<button type="button" onclick={() => model.transport.reconnect().catch(() => {})}>Use this window</button>{/if}
    </p>
  {/if}
  <div class="panes" class:side-hidden={sideHidden} bind:this={panesBox} bind:clientWidth={panesWidth} style:--side-columns={sideColumns}>
    <aside class="side" id="side-panel" bind:this={sideBox} bind:clientWidth={sideWidth} style:--todo-max="{Math.round(snap.todoShare * 100)}%">
      {#if workspace.instructions || workspace.todos.length}
        <!-- F6 stops here first: the instructions' entry and the TODO list. -->
        <div data-pane="todo" class="top-box">
          {#if workspace.instructions}
            <button type="button" class="instructions-entry" class:front={instructionsFront} onclick={showInstructions}>
              <span class="book"><Icon name="book" size={16} /></span>
              <span class="what"><span class="name">Instructions</span><span class="where">{instructionsWhere}</span></span>
              <Icon name="chevron" size={14} />
            </button>
          {/if}
          {#if workspace.todos.length}
            <div class="todo-box" id="todo-panel" bind:this={todoBox}><TodoPanel todos={workspace.todos} done={snap.todo} disabled={disabled} onToggle={(id, done) => model.setTodo(id, done)} /></div>
          {/if}
        </div>
      {/if}
      <div data-pane="tree" class="tree-box" bind:this={tree}>
        {#if workspace.todos.length}
          <!-- The splitter between the TODO list and the files sits on the line above the files. -->
          <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (A focusable ARIA window splitter supports arrow-key resize.) -->
          <div class="side-splitter across" class:dragging={todoDragging} role="separator" aria-orientation="horizontal" aria-label="Resize the TODO list"
            aria-controls="todo-panel" tabindex="0" aria-valuemin={Math.round(MIN_TODO * 100)} aria-valuemax={Math.round(MAX_TODO * 100)}
            aria-valuenow={Math.round(snap.todoShare * 100)} aria-valuetext="The TODO list takes at most {Math.round(snap.todoShare * 100)} percent of the height"
            title="Drag to give the TODO list or the files more room, or use the up and down arrows. Double click: usual size"
            onpointerdown={event => { if (startSplit(event)) todoDragging = true; }} onpointermove={todoDrag}
            onpointerup={() => { todoDragging = false; }} onpointercancel={() => { todoDragging = false; }} onlostpointercapture={() => { todoDragging = false; }}
            onkeydown={todoKeys} ondblclick={() => model.setTodoShare(DEFAULT_TODO)}></div>
        {/if}
        <FileTree folders={snap.folders} expanded={snap.expanded} activePath={snap.activePath} readOnly={disabled} {openIn} unsaved={unsavedPaths}
          onToggle={path => model.toggleFolder(path)} onOpen={open}
          onNew={(kind, folder) => { naming = { kind, folder }; }} onRename={path => { naming = { kind: 'rename', path, folder: dirname(path) }; }} onDelete={path => { deleting = path; }} />
      </div>
      <!-- The splitter between the column and the editor sits in the gap at the column's right. -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (A focusable ARIA window splitter supports arrow-key resize.) -->
      <div class="side-splitter upright" class:dragging={sideDragging} role="separator" aria-orientation="vertical" aria-label="Resize the left column"
        aria-controls="side-panel" tabindex="0" aria-valuemin={Math.round(MIN_SIDE * 100)} aria-valuemax={Math.round(MAX_SIDE * 100)} aria-valuenow={Math.round(sideNow * 100)}
        aria-valuetext="The left column takes {Math.round(sideNow * 100)} percent of the width"
        title="Drag to give the left column or the editor more room, or use the left and right arrows. Double click: usual width"
        onpointerdown={event => { if (startSplit(event)) sideDragging = true; }} onpointermove={sideDrag}
        onpointerup={() => { sideDragging = false; }} onpointercancel={() => { sideDragging = false; }} onlostpointercapture={() => { sideDragging = false; }}
        onkeydown={sideKeys} ondblclick={() => model.setSideShare(null)}></div>
    </aside>
    <div class="main" class:with-terminal={terminalVisible} style:--editor-share="{Math.round((1 - snap.terminalShare) * 1000)}fr" style:--terminal-share="{Math.round(snap.terminalShare * 1000)}fr">
      <div class="actions" role="toolbar" aria-label="Run, check and save">
        <!-- With the column away the button turns yellow and carries the TODO progress the column would have shown. -->
        <button type="button" class="side-toggle" data-side-toggle aria-label={sideHidden && workspace.todos.length ? `Sidebar, TODO ${ticked}/${workspace.todos.length} done` : 'Sidebar'} aria-expanded={!sideHidden} aria-controls="side-panel" onclick={sideClick}
          title="{sideHidden ? 'Show' : 'Hide'} the sidebar ({sideKeyName}){sideHidden && workspace.todos.length ? ` · TODO ${ticked} of ${workspace.todos.length} done` : ''}">
          <Icon name="sidebar" size={16} />{#if sideHidden && workspace.todos.length}<span class="progress-count" aria-hidden="true">{ticked}/{workspace.todos.length}</span>{/if}
        </button>
        <span class="divider" aria-hidden="true"></span>
        <!-- Run is what a student does most: it is the main button (the owner's mock). -->
        {#if snap.canRun}<button type="button" class="primary" onclick={() => run('run')} disabled={disabled}><Icon name="arrowRight" size={16} />Run</button>{/if}
        {#if snap.canCheck}<button type="button" onclick={() => run('check')} disabled={disabled}><Icon name="check" size={16} />Check</button>{/if}
        <!-- The terminals take room only when wanted: this shows the panel (opening a terminal if there is none) and hides it again. -->
        {#if snap.terminalAllowed || snap.terminals.length > 0}
          <button type="button" aria-pressed={terminalVisible} aria-controls="terminal-panel" onclick={toggleTerminal} disabled={snap.terminals.length === 0 && disabled}
            title={terminalVisible ? 'Hide the terminals (they keep running)' : snap.terminals.length ? 'Show the terminals' : 'Open a terminal'}>
            <Icon name="chevron" size={14} /><span>Terminal{snap.terminals.length && !terminalVisible ? ` (${snap.terminals.length})` : ''}</span>
          </button>
        {/if}
        <span class="spacer"></span>
        {#if snap.lastSubmit}<span class="submitted" role="status">Last Save {clock(snap.lastSubmit.at)}</span>{/if}
        <button type="button" onclick={submit} disabled={disabled || submitting}><Icon name="fileCheck" size={16} />Save</button>
        <button type="button" onclick={() => { confirmingFinish = true; }} disabled={disabled}><Icon name="done" size={16} />Finish exam…</button>
      </div>
      <!-- The editor: one pane, or two side by side with a splitter in the gap between them. A pane is kept by its id, so the one left when the
           other goes keeps its editor and its text size. A click or the keyboard in a pane makes it the one last used. -->
      <div class="editors" class:two={twoPanes} bind:this={editorBox} style:--pane-columns={paneColumns}>
        {#each snap.panes as pane, index (pane.id)}
          <div class="editor-box" role="group" aria-label={twoPanes ? (index === 0 ? 'Left editor pane' : 'Right editor pane') : 'Editor pane'} data-pane="editor-{index}" onfocusin={() => model.usePane(index)} onpointerdown={() => model.usePane(index)}>
            {#if index === 1}
              <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (A focusable ARIA window splitter supports arrow-key resize.) -->
              <div class="pane-splitter" class:dragging={paneDragging} role="separator" aria-orientation="vertical" aria-label="Resize the two panes of the editor" tabindex="0"
                aria-valuemin={Math.round(MIN_PANE * 100)} aria-valuemax={Math.round(MAX_PANE * 100)} aria-valuenow={Math.round(snap.paneShare * 100)}
                aria-valuetext="The left pane takes {Math.round(snap.paneShare * 100)} percent of the width"
                title="Drag to give one pane or the other more room, or use the left and right arrows. Double click: half and half"
                onpointerdown={event => { event.stopPropagation(); if (startSplit(event)) paneDragging = true; }} onpointermove={paneDrag}
                onpointerup={() => { paneDragging = false; }} onpointercancel={() => { paneDragging = false; }} onlostpointercapture={() => { paneDragging = false; }}
                onkeydown={paneKeys} ondblclick={() => model.setPaneShare(DEFAULT_PANE)}></div>
            {/if}
            <EditorPane bind:this={editors[pane.id]} {model} {store} paneId={pane.id} allTabs={snap.tabs}
              tabs={pane.items.map(path => (path === INSTRUCTIONS ? instructionsTab : tabsByPath.get(path))).filter(Boolean)}
              instructions={workspace.instructions} instructionsOpen={instructionsPane >= 0} onOpenInstructions={showInstructions}
              renderMarkdown={source => api.RenderMarkdown(source)} onOpenFile={path => open(path)}
              activePath={pane.active} side={twoPanes ? (index === 0 ? 'left' : 'right') : ''} used={!twoPanes || index === snap.activePane}
              canMove={twoPanes || pane.items.length > 1} readOnly={disabled} onClose={path => model.closeTab(path)} onCloseMany={paths => model.closeTabs(paths)}
              onMove={path => { model.moveTab(path); focusEditor(); }} onDragStart={(event, path) => dragStart(event, index, path)} draggedPath={tabDrag?.path} />
          </div>
        {/each}
      </div>
      {#if terminalVisible}
        <!-- A separator that can be focused is a control (the ARIA pattern of a window splitter): the arrows move it, Home and End go to the largest and the smallest
             terminal, and Enter or a double click go back to the usual size. -->
        <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (A focusable ARIA window splitter supports arrow-key resize.) -->
        <div class="splitter" class:dragging role="separator" aria-orientation="horizontal" aria-label="Resize the terminals" aria-controls="terminal-panel" tabindex="0"
          aria-valuemin={Math.round(MIN_SHARE * 100)} aria-valuemax={Math.round(MAX_SHARE * 100)} aria-valuenow={Math.round(snap.terminalShare * 100)}
          aria-valuetext="The terminals take {Math.round(snap.terminalShare * 100)} percent of the height" title="Drag to resize the terminals, or use the up and down arrows. Double click: usual size"
          onpointerdown={startDrag} onpointermove={drag} onpointerup={endDrag} onpointercancel={endDrag} onlostpointercapture={endDrag} onkeydown={splitterKeys}
          ondblclick={() => model.setTerminalShare(DEFAULT_SHARE)}></div>
      {/if}
      <div class="terminal-box" id="terminal-panel" data-pane="terminal" hidden={!terminalVisible} bind:this={terminalBox}>
        <TerminalPane {model} {clipboard} terminals={snap.terminals} activeTerm={snap.activeTerm} terminalAllowed={snap.terminalAllowed} readOnly={disabled} zoomIndex={snap.terminalZoom} onHide={hideTerminal} />
      </div>
    </div>
  </div>
</div>
{#if tabDrag}
  {#if tabDrag.mark}
    <div class="drop-mark {tabDrag.mark.kind}" aria-hidden="true" style:left="{tabDrag.mark.left}px" style:top="{tabDrag.mark.top}px" style:width="{tabDrag.mark.width}px" style:height="{tabDrag.mark.height}px"></div>
  {/if}
  <div class="held-tab" aria-hidden="true" style:left="{tabDrag.point.x + 12}px" style:top="{tabDrag.point.y + 14}px">{tabDrag.name}</div>
{/if}
{#if naming}
  <NameDialog title={naming.kind === 'rename' ? `Rename ${basename(naming.path)}` : naming.kind === 'folder' ? 'New folder' : 'New file'} label={naming.kind === 'rename' ? 'New name' : 'Name'}
    initial={naming.kind === 'rename' ? basename(naming.path) : ''} where={naming.kind === 'rename' ? '' : naming.folder || 'the project folder'} confirmLabel={naming.kind === 'rename' ? 'Rename' : 'Create'}
    onSubmit={create} onCancel={() => { naming = null; }} />
{/if}
{#if confirmingFinish}
  <ConfirmDialog tone="alarm" eyebrow="Final step" icon="fileCheck" danger title="Finish your exam now?" subtitle={workspace.title} confirmLabel="Finish my exam" cancelLabel="Keep working"
    disabled={disabled || finishWorking} onConfirm={finish} onCancel={() => { if (!finishWorking) confirmingFinish = false; }}>
    <div class="fact ok">
      <span class="mk"><Icon name="check" size={13} /></span>
      <div>
        <p class="h">Your files are saved, and a copy is submitted, when you finish.</p>
        <p>{snap.unsaved ? 'You have changes that are not saved yet: they are saved first.' : 'Everything you have typed is saved.'} {snap.lastSubmit ? `Your last Save was at ${clock(snap.lastSubmit.at)}.` : 'You have not pressed Save yet.'}</p>
      </div>
    </div>
    <div class="fact {ticked < workspace.todos.length ? 'warn' : 'ok'}">
      <span class="mk"><Icon name={ticked < workspace.todos.length ? 'warning' : 'check'} size={13} /></span>
      <div>
        <p class="h">You have ticked {ticked} of {workspace.todos.length} items of the TODO list.</p>
        <p>Your instructor sees your ticks as what you say you did; they are not checked.</p>
      </div>
    </div>
    <p class="note alert"><Icon name="warning" size={16} /><span><strong>This is final:</strong> you will not be able to change your files, run anything or open the workspace again.</span></p>
  </ConfirmDialog>
{/if}
{#if deleting}
  <ConfirmDialog icon="deleteExam" danger title="Delete {confirmName}?" subtitle={deleting} confirmLabel="Delete" cancelLabel="Keep it" disabled={disabled} onConfirm={confirmDelete} onCancel={() => { deleting = null; }}>
    <p class="note alert"><Icon name="warning" size={16} /><span>{deletingFolder ? 'The folder and everything in it will be deleted.' : 'The file will be deleted.'} This cannot be undone.</span></p>
  </ConfirmDialog>
{/if}
<style>
  /* The workspace fills the window below the toolbar. Its rows are the banner (when there is one) and the panes, which take the rest. */
  .ide { display: flex; flex-direction: column; gap: var(--space-2); height: calc(100vh - var(--ide-top, 8rem) - 1.5rem); min-height: 32rem; }
  .banner { display: flex; align-items: center; gap: var(--space-2); margin: 0; padding: .5rem .75rem; border-radius: var(--radius-ctl); border: 1px solid var(--border-subtle); background: var(--warn-fill); color: var(--warn-text); font-size: var(--text-sm); }
  .banner.pending { background: var(--info-fill, var(--bg-raised)); color: var(--text-main); }
  .banner.danger { background: var(--alert-fill); color: var(--alert-text); }
  .banner button { margin: 0 0 0 auto; }
  /* The column of the instructions and the files is 15 to 21rem until the student gives it a share of the width (--side-columns). */
  .panes { flex: 1 1 0; min-height: 0; display: grid; grid-template-columns: var(--side-columns, minmax(15rem, 21rem) minmax(0, 1fr)); gap: var(--space-2); }
  /* The left column: the instructions' entry, the TODO list (as tall as it needs, up to its share of the column, --todo-max), and the files. */
  .side { position: relative; display: flex; flex-direction: column; gap: var(--space-2); min-height: 0; min-width: 0; }
  .top-box { display: flex; flex-direction: column; gap: var(--space-2); flex: 0 1 auto; min-height: 0; max-height: calc(var(--todo-max, 35%) + 4.5rem); }
  .todo-box { flex: 0 1 auto; min-height: 3.5rem; max-height: 100%; display: grid; grid-template-rows: minmax(0, 1fr); background: var(--bg-raised); border: 1px solid var(--border-subtle); border-radius: var(--radius-ctl); overflow: hidden; }
  .tree-box { position: relative; flex: 1 1 0; min-height: 8rem; display: grid; }
  .instructions-entry { display: flex; flex: none; align-items: center; gap: .6rem; margin: 0; padding: .5rem .65rem; border: 1px solid var(--border-subtle); border-radius: var(--radius-ctl); background: var(--bg-raised); box-shadow: none; color: var(--text-main); text-align: left; }
  .instructions-entry:hover { background: var(--hover-fill); }
  .instructions-entry.front { border-color: var(--action-primary); background: var(--selection-fill); }
  .instructions-entry .book { display: grid; place-items: center; width: 1.9rem; height: 1.9rem; border-radius: var(--radius-ctl); background: var(--selection-fill); color: var(--action-primary); }
  .instructions-entry.front .book { background: var(--bg-raised); }
  .instructions-entry .what { display: grid; flex: 1; min-width: 0; }
  .instructions-entry .name { font-weight: 700; }
  .instructions-entry .where { color: var(--text-main); font-size: var(--text-xs); }
  /* The column's splitters are strips of the gaps (out of the grid's flow): at the column's right edge, and above the files. */
  .side-splitter { position: absolute; z-index: 1; touch-action: none; border-radius: 4px; display: grid; place-items: center; }
  .side-splitter::before { content: ''; border-radius: 2px; background: var(--text-muted); opacity: .5; }
  .side-splitter.upright { top: 0; bottom: 0; right: calc(var(--space-2) * -1); width: var(--space-2); cursor: col-resize; }
  .side-splitter.upright::before { width: 3px; height: 3rem; }
  .side-splitter.across { left: 0; right: 0; top: calc(var(--space-2) * -1); height: var(--space-2); cursor: row-resize; }
  .side-splitter.across::before { width: 3rem; height: 3px; }
  .side-splitter:hover::before, .side-splitter.dragging::before, .side-splitter:focus-visible::before { background: var(--action-primary); opacity: 1; }
  .side-splitter:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -1px; }
  /* The editor has all the room until a terminal is wanted, and then about two thirds of it. */
  .main { display: grid; grid-template-rows: auto minmax(0, 1fr); gap: var(--space-2); min-height: 0; min-width: 0; }
  .main.with-terminal { grid-template-rows: auto minmax(0, var(--editor-share, 650fr)) 0 minmax(6rem, var(--terminal-share, 350fr)); }
  /* The splitter is the strip of the gap between the editor and the terminals: it has no row of its own (a row of 0, whose margin lifts it into the gap
     above), and the terminals are lifted by one gap so that the space between the two is what it was before the splitter. */
  .splitter { z-index: 1; height: var(--space-2); margin-top: calc(var(--space-2) * -1); cursor: row-resize; touch-action: none; border-radius: 4px; display: grid; place-items: center; }
  .splitter::before { content: ''; width: 3rem; height: 3px; border-radius: 2px; background: var(--text-muted); opacity: .5; }
  .splitter:hover::before, .splitter.dragging::before { background: var(--action-primary); opacity: 1; }
  .splitter:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -1px; }
  .splitter:focus-visible::before { background: var(--action-primary); opacity: 1; }
  .with-terminal .terminal-box { margin-top: calc(var(--space-2) * -1); }
  .editor-box, .terminal-box { min-height: 0; display: grid; }
  /* The editors' row: one pane, or two side by side (--pane-columns), and the splitter between them is the strip of the gap, as the others. */
  .editors { min-height: 0; min-width: 0; display: grid; grid-template-columns: var(--pane-columns, minmax(0, 1fr)); gap: var(--space-2); }
  .editor-box { position: relative; min-width: 0; }
  .pane-splitter { position: absolute; z-index: 1; top: 0; bottom: 0; left: calc(var(--space-2) * -1); width: var(--space-2); cursor: col-resize; touch-action: none; border-radius: 4px; display: grid; place-items: center; }
  .pane-splitter::before { content: ''; width: 3px; height: 3rem; border-radius: 2px; background: var(--text-muted); opacity: .5; }
  .pane-splitter:hover::before, .pane-splitter.dragging::before, .pane-splitter:focus-visible::before { background: var(--action-primary); opacity: 1; }
  .pane-splitter:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -1px; }
  .terminal-box[hidden] { display: none; }
  .actions { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); }
  .actions button { display: inline-flex; align-items: center; gap: .35rem; margin: 0; }
  .actions button[aria-pressed="true"] { background: var(--selection-fill); }
  .actions button[aria-pressed="true"] :global(svg) { transform: rotate(90deg); }
  .actions .side-toggle[aria-expanded="false"] { background: var(--warn-fill); color: var(--warn-text); border-color: var(--warn-text); }
  .actions .side-toggle[aria-expanded="false"] :global(.column) { display: none; }
  .progress-count { font-size: var(--text-xs); font-weight: 700; font-variant-numeric: tabular-nums; }
  .divider { align-self: stretch; width: 1px; margin: .15rem .1rem; background: var(--border-subtle); }
  /* The column put away (Ctrl+B): the editor and the terminals have the whole width. */
  .panes.side-hidden { grid-template-columns: minmax(0, 1fr); }
  .panes.side-hidden .side { display: none; }
  .spacer { flex: 1; }
  .submitted { color: var(--ok-text); font-size: var(--text-sm); }
  .note { display: flex; gap: var(--space-2); }
  /* A tab being dragged: nothing else is selected by the pointer's way, and the mark and the name lie over the page without taking the pointer. */
  .dragging-tab { cursor: grabbing; -webkit-user-select: none; user-select: none; }
  .dragging-tab :global(*) { cursor: grabbing !important; }
  .drop-mark, .held-tab { position: fixed; z-index: 30; pointer-events: none; }
  .drop-mark.line { background: var(--action-primary); border-radius: 2px; }
  .drop-mark.area { background: var(--selection-fill); border: 2px dashed var(--action-primary); border-radius: var(--radius-ctl); opacity: .7; }
  .held-tab { padding: .25rem .6rem; background: var(--bg-raised); border: 1px solid var(--action-primary); border-radius: var(--radius-ctl); box-shadow: var(--shadow-raised); color: var(--text-main); font-family: var(--font-mono); font-size: var(--text-sm); white-space: nowrap; }
  @media (max-width: 900px) {
    .ide { height: auto; }
    .panes { grid-template-columns: minmax(0, 1fr); grid-template-rows: auto minmax(36rem, 1fr); }
    .top-box { max-height: none; }
    .todo-box { max-height: 16rem; }
    .tree-box { flex: none; height: 16rem; }
    /* The column is the whole width, above the editor: nothing to resize. Two panes are one above the other. */
    .side-splitter, .pane-splitter { display: none; }
    .editors.two { grid-template-columns: minmax(0, 1fr); grid-auto-rows: minmax(14rem, 1fr); }
    .panes.side-hidden { grid-template-rows: minmax(36rem, 1fr); }
  }
</style>
