<script>
  import { onMount, tick } from 'svelte';
  import { Terminal } from '@xterm/xterm';
  import { FitAddon } from '@xterm/addon-fit';
  import '@xterm/xterm/css/xterm.css';
  import { clipboardChord } from './terminal-clipboard.js';

  // One terminal of the student's workspace, drawn with xterm.js. What the program prints arrives through the model (which keeps it
  // until this view exists); what the student types goes back through it. A terminal with no keyboard (an exam without terminals,
  // a program that ended, a connection that is down) shows its output and takes no keys.
  // zoom is the student's own text size for the terminals (sizes.js), on top of the exam's: it comes from the model, not from this view, because a
  // view is made again for each terminal, and the size chosen must not be lost with the one that was closed.
  let { model, clipboard, info, active, readOnly, keyboard, zoom = 1 } = $props();
  let host;
  let xterm;
  let fit;

  // xterm.js draws with real colors, not CSS variables: the page reads the theme's tokens of the dark terminal (--term-*) and hands it the
  // values. A token the theme does not have is left out, and xterm's own default stands.
  const names = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];
  function theme() {
    const css = getComputedStyle(document.documentElement);
    const token = name => css.getPropertyValue(name).trim() || undefined;
    const colors = { background: token('--term-ground'), foreground: token('--term-text'), cursor: token('--term-cursor'), cursorAccent: token('--term-ground'),
      selectionBackground: token('--term-selection'), selectionForeground: token('--term-text') };
    for (const name of names) {
      colors[name] = token(`--term-${name}`);
      colors[`bright${name[0].toUpperCase()}${name.slice(1)}`] = token(`--term-bright-${name}`);
    }
    return colors;
  }

  // The text is 14 px at the exam's usual size, and as much more or less as the application's A− and A+ and the student's own say.
  function size() {
    if (!xterm || !host) return;
    const scale = parseFloat(getComputedStyle(host).getPropertyValue('--exam-scale')) || 1;
    xterm.options.fontSize = Math.round(14 * scale * zoom);
    refit();
  }

  function refit() {
    if (!xterm || !host || host.offsetParent === null) return;
    try { fit.fit(); } catch { /* the panel has no size yet */ }
  }

  // A terminal that has ended or has no keyboard can be copied from, and not pasted into.
  function copySelection() {
    if (xterm?.hasSelection()) clipboard?.copy(xterm.getSelection());
  }
  async function pasteFromClipboard() {
    if (!xterm || !keyboard || readOnly) return;
    const text = await clipboard?.paste();
    if (text) xterm?.paste(text);
  }

  onMount(() => {
    xterm = new Terminal({ fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--font-mono').trim() || 'monospace', fontSize: 14, scrollback: 5000,
      cursorBlink: true, theme: theme(), disableStdin: !keyboard || readOnly, allowProposedApi: false, macOptionIsMeta: true });
    fit = new FitAddon();
    xterm.loadAddon(fit);
    xterm.open(host);
    xterm.textarea?.setAttribute('aria-label', `${info.title} input`);
    // F6 moves between the panes of the workspace, as in a desktop application; the terminal must not take it for a key. Ctrl+Shift+C copies what is
    // selected in the terminal and Ctrl+Shift+V pastes (Ctrl+C and Ctrl+V are the program's, and go to it): the page acts on the key going down and the
    // terminal never sees any of the three events of the chord.
    xterm.attachCustomKeyEventHandler(event => {
      if (event.key === 'F6') return false;
      const chord = clipboardChord(event);
      if (!chord) return true;
      if (event.type === 'keydown') { event.preventDefault(); if (chord === 'copy') copySelection(); else pasteFromClipboard(); }
      return false;
    });
    xterm.onData(data => model.type(info.term, data));
    xterm.onResize(({ cols, rows }) => model.resizeTerminal(info.term, cols, rows));
    const sink = { write: bytes => xterm.write(bytes), reset: () => xterm.reset() };
    model.registerSink(info.term, sink);
    // Fitting changes the size the observer watches: it is done on the next frame, outside the observer's own notification.
    let frame = 0;
    // The application's A− and A+ buttons size the text of the exam, the terminals' too.
    window.addEventListener('exam-text-size', size);
    size();
    const watcher = new ResizeObserver(() => { cancelAnimationFrame(frame); frame = requestAnimationFrame(refit); });
    watcher.observe(host);
    refit();
    return () => { window.removeEventListener('exam-text-size', size); cancelAnimationFrame(frame); watcher.disconnect(); model.unregisterSink(info.term, sink); xterm.dispose(); xterm = null; };
  });

  $effect(() => { if (xterm) xterm.options.disableStdin = !keyboard || readOnly; });
  $effect(() => { zoom; size(); });
  $effect(() => { if (active) tick().then(refit); });

  export function focus() { xterm?.focus(); }
</script>
<div class="terminal" class:active hidden={!active} bind:this={host} role="region" aria-label="{info.title} output"></div>
<style>
  .terminal { height: 100%; min-height: 0; padding: .25rem .4rem; background: var(--term-ground); overflow: hidden; }
  .terminal :global(.xterm) { height: 100%; }
  .terminal :global(.xterm-viewport) { background-color: var(--term-ground) !important; }
  .terminal:focus-within { box-shadow: inset 0 0 0 2px var(--term-cursor); }
</style>
