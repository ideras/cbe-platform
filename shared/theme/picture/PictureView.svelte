<script>
  import { tick, untrack } from 'svelte';
  import { FIT, PICTURE_ZOOMS, PIXEL_ZOOMS, sharpAt, fitScale, stepPictureZoom, zoomLabel, pixelAt, movePixel, pixelText } from './picture.js';

  // A picture file shown as the picture it is, in the student's IDE and in the proctor's review (docs/workspace/student-ide.md, "Editor"
  // and "Pictures"; docs/workspace/proctor-view.md, "Files"): an SVG's (what Graphviz makes of an automaton, for one), or a PNG's, a
  // JPEG's, a PPM's that a program saved. `address` is a data: address (picture.js, bytes.js), drawn
  // by an <img> and nothing else, never the file put into the page: the file comes from the student's container, and an image runs no
  // script and loads nothing from elsewhere. It starts at Fit; the zoom steps are of the picture's own size, and a picture larger than the
  // room is moved with the scroll bars, the arrow keys or the wheel. Nothing is written anywhere. `details` says what the file is ("PNG ·
  // 473 KB"), shown with the picture's size; `onSource`, when the picture has a text, shows it.
  //
  // A file that is being written while it is read (dot writes it, the IDE reads it about 0.3 s after the change) is a picture that cannot
  // be drawn for a moment: that is a short notice, never an error, and the next change of the file draws it again.
  // place is where this tab's picture was when the tab went to the back ({ zoom, left, top }, kept by the editor pane while the tab is open):
  // the picture comes back at that zoom and scrolled there. It is the object of the tab the view was made for, read once.
  //
  // `pixels` is a picture of pixels (a PNG, a JPEG, a PPM: not an SVG), which has the pixel inspector (docs/workspace/student-ide.md,
  // "Pictures"): the column and row of the pixel under the mouse and its value, as a program reads them; a click holds a pixel (marked on
  // the picture, its value kept while the mouse is elsewhere), Shift and the arrow keys move the held one, Escape lets it go. Its zoom goes
  // on to 3200 %, with sharp pixels past 400 %, or whenever it is enlarged when the student ticks Sharp pixels: `options` (a SvelteMap the
  // application shares among its pictures) keeps that choice as 'sharp'.
  let { name, address = '', details = '', alt = '', onSource = null, place: given = {}, pixels = false, options = null } = $props();
  const place = untrack(() => given);
  let region = $state(null);
  let roomWidth = $state(0);
  let roomHeight = $state(0);
  let zoom = $state(place.zoom ?? FIT);
  const GAP = 12; // px around the picture
  const steps = $derived(pixels ? PIXEL_ZOOMS : PICTURE_ZOOMS);

  // The picture shown is the last one that could be drawn: a new address is tried first in an image of its own, off the page, so the one on
  // the page changes only when the new one is ready (no blank moment, no broken image) and keeps its zoom and its place.
  let drawn = $state(null); // { address, width, height }
  let failed = $state(''); // the address that could not be drawn
  $effect(() => {
    const next = address;
    if (!next || untrack(() => drawn?.address) === next) return;
    let current = true;
    const probe = new Image();
    probe.onload = () => {
      if (!current) return;
      // An SVG with no size and no viewBox has none to draw at.
      if (probe.naturalWidth > 0 && probe.naturalHeight > 0) { drawn = { address: next, width: probe.naturalWidth, height: probe.naturalHeight }; failed = ''; }
      else failed = next;
    };
    probe.onerror = () => { if (current) failed = next; };
    probe.src = next;
    return () => { current = false; probe.onload = null; probe.onerror = null; };
  });
  const broken = $derived(!address || failed === address);
  const shown = $derived(broken ? null : drawn);

  const scale = $derived(shown ? (zoom === FIT ? fitScale(shown.width, shown.height, roomWidth - 2 * GAP, roomHeight - 2 * GAP) : zoom) : 1);
  const width = $derived(shown ? Math.max(1, Math.floor(shown.width * scale)) : 0);
  const height = $derived(shown ? Math.max(1, Math.floor(shown.height * scale)) : 0);
  const canStep = delta => Boolean(shown) && stepPictureZoom(zoom, scale, delta, steps) !== zoom;
  const sharpAlways = $derived(Boolean(options?.get('sharp')));
  const sharp = $derived(pixels && sharpAt(scale, sharpAlways));

  // A change of the zoom keeps the point under the anchor (the middle of the room, or the mouse) where it was.
  async function zoomTo(next, anchor) {
    if (!shown || next === zoom || !region) return;
    const x = anchor?.x ?? region.clientWidth / 2;
    const y = anchor?.y ?? region.clientHeight / 2;
    const across = (region.scrollLeft + x) / region.scrollWidth;
    const down = (region.scrollTop + y) / region.scrollHeight;
    zoom = next;
    place.zoom = next;
    await tick();
    region.scrollLeft = across * region.scrollWidth - x;
    region.scrollTop = down * region.scrollHeight - y;
  }
  const step = (delta, anchor) => zoomTo(stepPictureZoom(zoom, scale, delta, steps), anchor);

  // ----- the pixel inspector ---------------------------------------------------------------------------------------------------------

  let image = $state(null); // the <img> on the page
  let marker = $state(null);
  let hover = $state(null); // { x, y } of the pixel under the mouse
  let held = $state(place.held ?? null); // { x, y } of the pixel a click or a key holds, kept in `place` with the zoom
  let loaded = $state(''); // the address the <img> on the page has drawn: its pixels can be read
  const inside = point => Boolean(point && shown && point.x < shown.width && point.y < shown.height);
  const heldHere = $derived(pixels && inside(held) ? held : null);
  const pointed = $derived(pixels && shown ? (inside(hover) ? hover : heldHere) : null);

  // A pixel's value is what the webview decoded, read through a canvas of one pixel: the pixel drawn into it at its own size and read
  // back. Nothing is kept of the picture but what is on the page. A webview that will not let the page read a picture gives no value.
  let reader = null;
  function valueOf(point) {
    if (!point || !image?.complete || !image.naturalWidth) return null;
    if (!reader) {
      const canvas = document.createElement('canvas');
      canvas.width = 1;
      canvas.height = 1;
      reader = canvas.getContext('2d', { willReadFrequently: true });
      if (!reader) return null;
    }
    try {
      reader.clearRect(0, 0, 1, 1);
      reader.imageSmoothingEnabled = false;
      reader.drawImage(image, point.x, point.y, 1, 1, 0, 0, 1, 1);
      const [r, g, b, a] = reader.getImageData(0, 0, 1, 1).data;
      return { r, g, b, a };
    } catch {
      return null;
    }
  }
  const ready = $derived(Boolean(shown) && loaded === shown.address);
  const value = $derived(ready && pointed ? valueOf(pointed) : null);
  const text = $derived(value ? pixelText(value) : null);
  // What a screen reader says of the held pixel, when it is held or moved.
  const heldValue = $derived(ready && heldHere ? valueOf(heldHere) : null);
  const heldSaid = $derived(heldHere && heldValue ? `Pixel x ${heldHere.x}, y ${heldHere.y}: ${pixelText(heldValue).spoken}.` : '');
  // The mark around the held pixel: the pixel's own square when it is large enough to see, else a small square centred on it.
  const mark = $derived.by(() => {
    if (!heldHere || !shown) return null;
    const across = width / shown.width;
    const down = height / shown.height;
    const w = Math.max(across, 7);
    const h = Math.max(down, 7);
    return { left: (heldHere.x + 0.5) * across - w / 2, top: (heldHere.y + 0.5) * down - h / 2, width: w, height: h };
  });

  function pixelUnder(event) {
    if (!image || !shown) return null;
    const box = image.getBoundingClientRect();
    return pixelAt(event.clientX - box.left, event.clientY - box.top, box.width, box.height, shown.width, shown.height);
  }
  function pointing(event) {
    const at = pixelUnder(event);
    if (at && (at.x !== hover?.x || at.y !== hover?.y)) hover = at;
  }
  // A click holds the pixel under the mouse; a click on the held one lets it go.
  function hold(event) {
    const at = pixelUnder(event);
    if (!at) return;
    held = heldHere && heldHere.x === at.x && heldHere.y === at.y ? null : at;
    place.held = held;
  }
  // The pixel in the middle of what the room shows of the picture: where the keys start when nothing is held.
  function middle() {
    const box = image.getBoundingClientRect();
    const room = region.getBoundingClientRect();
    const x = (Math.max(box.left, room.left) + Math.min(box.right, room.right)) / 2 - box.left;
    const y = (Math.max(box.top, room.top) + Math.min(box.bottom, room.bottom)) / 2 - box.top;
    return pixelAt(x, y, box.width, box.height, shown.width, shown.height);
  }
  // The held pixel is scrolled into the room when a key moves it out.
  function showHeld() {
    if (!marker || !region) return;
    const box = marker.getBoundingClientRect();
    const room = region.getBoundingClientRect();
    const left = room.left + region.clientLeft;
    const top = room.top + region.clientTop;
    if (box.left < left) region.scrollLeft -= left - box.left + GAP;
    else if (box.right > left + region.clientWidth) region.scrollLeft += box.right - left - region.clientWidth + GAP;
    if (box.top < top) region.scrollTop -= top - box.top + GAP;
    else if (box.bottom > top + region.clientHeight) region.scrollTop += box.bottom - top - region.clientHeight + GAP;
  }
  const ARROWS = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };
  function inspectKeys(event) {
    if (!pixels || !shown || !image || !region) return false;
    if (event.shiftKey && !event.ctrlKey && !event.metaKey && ARROWS[event.key]) {
      const [dx, dy] = ARROWS[event.key];
      held = heldHere ? movePixel(heldHere, dx, dy, shown.width, shown.height) : middle();
      place.held = held;
      hover = null;
      tick().then(showHeld);
      return true;
    }
    if (event.key === 'Escape' && heldHere && !event.shiftKey && !event.ctrlKey && !event.metaKey) {
      event.stopPropagation();
      held = null;
      place.held = null;
      return true;
    }
    return false;
  }

  // The scroll is kept as the student moves the picture, and given back once the picture is drawn again (at its zoom, so that the room has
  // its size). A region that is leaving the page says nothing.
  let restored = false;
  $effect(() => {
    if (!shown || restored || !region) return;
    restored = true;
    const { left = 0, top = 0 } = place;
    if (left || top) tick().then(() => { if (region) { region.scrollLeft = left; region.scrollTop = top; } });
  });
  function keepPlace() {
    if (!restored || !region?.isConnected || region.clientWidth === 0) return;
    place.left = region.scrollLeft;
    place.top = region.scrollTop;
  }
  // + − and 0 when the picture or its buttons have the keyboard, with Ctrl too (which would otherwise zoom the whole window).
  function keys(event) {
    if (event.altKey) return;
    if (inspectKeys(event)) { event.preventDefault(); return; }
    const delta = { '+': 1, '=': 1, '-': -1, '−': -1, '_': -1, '0': 0 }[event.key];
    if (delta === undefined) return;
    event.preventDefault();
    step(delta);
  }

  // Ctrl and the wheel zoom about the mouse, as in a picture viewer. A trackpad sends many small steps: they are gathered into one.
  $effect(() => {
    const node = region;
    if (!node) return;
    let gathered = 0;
    const wheel = event => {
      if (!event.ctrlKey) return;
      event.preventDefault();
      gathered += event.deltaMode === 0 ? event.deltaY : Math.sign(event.deltaY) * 100;
      if (Math.abs(gathered) < 50) return;
      const box = node.getBoundingClientRect();
      step(gathered < 0 ? 1 : -1, { x: event.clientX - box.left, y: event.clientY - box.top });
      gathered = 0;
    };
    node.addEventListener('wheel', wheel, { passive: false });
    return () => node.removeEventListener('wheel', wheel);
  });

  export function focus() { region?.focus(); }
</script>
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="picture" onkeydown={keys}>
  <!-- The names start with what is drawn on the buttons (WCAG's "label in name"). A button at the end of the steps says so and keeps the focus. -->
  <div class="bar" role="group" aria-label="Picture zoom">
    <button type="button" aria-pressed={zoom === FIT} aria-disabled={!shown} title="The whole picture in view (0)" onclick={() => zoomTo(FIT)}>Fit</button>
    <button type="button" aria-label="− Zoom out" aria-disabled={!canStep(-1)} title="Zoom out (−)" onclick={() => step(-1)}>−</button>
    <button type="button" aria-label="+ Zoom in" aria-disabled={!canStep(1)} title="Zoom in (+)" onclick={() => step(1)}>+</button>
    <button type="button" aria-label="100 % Actual size" aria-disabled={!shown || (zoom !== FIT && scale === 1)} title="The picture at its own size" onclick={() => zoomTo(1)}>100 %</button>
    {#if pixels && shown && options}
      <label class="choice" title="Each pixel a square whenever the picture is enlarged; past 400 % it always is"><input type="checkbox" checked={sharpAlways}
        onchange={event => options.set('sharp', event.currentTarget.checked)} />Sharp pixels</label>
    {/if}
    {#if shown && details}<span class="details">{details} · {shown.width} × {shown.height} px</span>{/if}
    {#if shown}<span class="level">{zoomLabel(scale)}</span>{/if}
  </div>
  <!-- The region takes the keyboard so that the arrow keys scroll a picture larger than the room (a scrolling region a keyboard cannot
       reach is an accessibility fault of its own). -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div class="region" role="region" aria-label="Picture of {name}" tabindex="0" style:padding="{GAP}px" onscroll={keepPlace} bind:this={region} bind:clientWidth={roomWidth} bind:clientHeight={roomHeight}>
    {#if broken}
      <div class="cannot" role="status">
        <p>This file cannot be drawn as a picture yet.</p>
        {#if onSource}<button type="button" onclick={() => onSource()}>Show the source</button>
        {:else}<p class="hint">If a program is writing it, it is drawn when the file changes again.</p>{/if}
      </div>
    {:else if shown}
      <div class="canvas">
        <!-- The mouse points at a pixel and a click holds it; the keyboard does the same with Shift and the arrow keys on the region. -->
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
        <img src={shown.address} alt={alt || `Picture drawn by ${name}`} draggable="false" class:sharp class:inspected={pixels} style:width="{width}px" style:height="{height}px"
          bind:this={image} onload={() => { loaded = shown?.address ?? ''; }} onmousemove={pixels ? pointing : null} onmouseleave={pixels ? () => { hover = null; } : null}
          onclick={pixels ? hold : null} />
        {#if mark}<span class="pixel-mark" bind:this={marker} aria-hidden="true" style:left="{mark.left}px" style:top="{mark.top}px" style:width="{mark.width}px" style:height="{mark.height}px"></span>{/if}
      </div>
    {/if}
  </div>
  {#if pixels && shown}
    <!-- The pixel under the mouse, or the held one: where it is and its value, as text the student can select and copy. -->
    <p class="pixel">
      {#if pointed}
        <span class="where">x {pointed.x} · y {pointed.y}</span>
        {#if text}
          <span class="swatch" aria-hidden="true" style:background-color={text.hex}></span>
          <span class="rgb">{text.rgb}</span>
          <span class="hex">{text.hex}</span>
          {#if text.alpha}<span class="alpha">{text.alpha}</span>{/if}
        {/if}
        {#if heldHere && pointed.x === heldHere.x && pointed.y === heldHere.y}<span class="held">Held · Esc lets it go</span>{/if}
      {:else}
        <span class="hint">Point at a pixel to read its value. A click holds it; Shift and the arrow keys move it.</span>
      {/if}
    </p>
    <p class="visually-hidden" role="status">{heldSaid}</p>
  {/if}
</div>
<style>
  .picture { display: flex; flex-direction: column; min-height: 0; min-width: 0; height: 100%; background: var(--bg-raised); }
  .bar { display: flex; flex: none; align-items: stretch; gap: 1px; border-bottom: 1px solid var(--border-subtle); background: var(--bg-raised); }
  .bar button { margin: 0; padding: .2rem .6rem; border: 0; border-radius: 0; background: var(--transparent); box-shadow: none; color: var(--text-main); font-size: var(--text-sm); font-weight: 700; white-space: nowrap; }
  .bar button[aria-pressed="true"] { background: var(--selection-fill); }
  .bar button[aria-disabled="true"] { opacity: .45; cursor: default; }
  .bar button[aria-disabled="true"]:hover { background: var(--transparent); border-color: var(--transparent); color: var(--text-main); }
  .bar button:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -2px; }
  .choice { display: flex; align-items: center; gap: .35rem; margin: 0; padding: .2rem .6rem; color: var(--text-main); font-size: var(--text-sm); font-weight: 700; white-space: nowrap; cursor: pointer; }
  .choice input { margin: 0; accent-color: var(--action-primary); cursor: pointer; }
  /* What the file is goes to the right, before the zoom, and gives way first when the pane is narrow. */
  .details { align-self: center; min-width: 0; margin-left: auto; padding-left: .75rem; overflow: hidden; color: var(--text-muted); font-size: var(--text-sm); text-overflow: ellipsis; white-space: nowrap; }
  .details + .level { margin-left: 0; }
  .level { align-self: center; margin-left: auto; padding: 0 .75rem; color: var(--text-main); font-family: var(--font-mono); font-size: var(--text-sm); white-space: nowrap; }
  /* The picture is centred while it is smaller than the room (the auto margins), and scrolls from its edges when it is larger. */
  .region { display: flex; flex: 1 1 0; min-height: 0; overflow: auto; background: var(--bg-secondary); }
  .region:focus-visible { outline: 2px solid var(--action-primary); outline-offset: -2px; }
  /* A white ground, as the exam's pictures have (--figure-bg): a drawing in black on nothing would sit on the page's ground otherwise. Not
     draggable, so the picture is not dragged out of the window or into a terminal. */
  .canvas { position: relative; flex: none; margin: auto; }
  img { display: block; max-width: none; background: var(--figure-bg); box-shadow: 0 0 0 1px var(--border-subtle); -webkit-user-drag: none; user-select: none; }
  /* Past 400 % each pixel is a square of one colour, so that the one the mouse is on is the one that is read. */
  img.sharp { image-rendering: pixelated; }
  img.inspected { cursor: crosshair; }
  /* The held pixel: a light ring inside a dark one, seen on any colour. */
  .pixel-mark { position: absolute; box-sizing: border-box; pointer-events: none; border: 1px solid var(--figure-bg); outline: 2px solid var(--text-main); }
  .pixel { display: flex; flex: none; flex-wrap: wrap; align-items: center; gap: .15rem .75rem; min-height: 1.9rem; margin: 0; padding: .2rem .75rem;
    border-top: 1px solid var(--border-subtle); background: var(--bg-raised); color: var(--text-main); font-size: var(--text-sm); }
  /* The numbers keep their places as the mouse moves. */
  .where, .rgb, .hex, .alpha { font-family: var(--font-mono); font-variant-numeric: tabular-nums; white-space: nowrap; }
  .where { min-width: 13ch; }
  .rgb { min-width: 23ch; }
  .swatch { width: 1rem; height: 1rem; flex: none; border-radius: 3px; box-shadow: 0 0 0 1px var(--control-border); }
  .swatch + .rgb { margin-left: -.4rem; }
  .held { margin-left: auto; color: var(--action-hover); font-weight: 700; white-space: nowrap; }
  .hint { color: var(--text-muted); }
  .visually-hidden { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip-path: inset(50%); white-space: nowrap; border: 0; }
  .cannot { display: flex; flex-direction: column; align-items: center; gap: var(--space-2); margin: auto; color: var(--text-main); text-align: center; }
  .cannot p { margin: 0; }
  .cannot .hint { color: var(--text-muted); font-size: var(--text-sm); }
  .cannot button { margin: 0; }
</style>
