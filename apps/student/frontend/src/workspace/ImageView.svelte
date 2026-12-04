<script>
  import { onDestroy, tick, untrack } from 'svelte';
  import PictureView from '../../../../../shared/theme/picture/PictureView.svelte';
  import { pictureFromBytes, formatSize, PICTURE_LIMIT } from '../../../../../shared/theme/picture/bytes.js';
  import { readFileBytes, PIECE } from './image.js';

  // A picture file that is not text, opened from the file tree (docs/workspace/student-ide.md, "Pictures"): a PNG a program saved
  // (cv2.imwrite, plt.savefig), a JPEG, a GIF (which plays), a WebP, a BMP, an ICO, or a PBM, PGM or PPM in bytes. It is read from the
  // workspace in pieces (image.js) and drawn by PictureView, which keeps its zoom and its scroll in `place`.
  //
  // `change` is the model's count of the changes of the file: at each one the file is read again, and the picture on the page stays until
  // the new one is ready, as it does when the new one cannot be read (a program still writing it, the file deleted): a short notice says
  // so. What was read is kept in the editor store (`kept` on the way in, `keep` on the way out), so a tab that comes to the front again is
  // drawn at once, and read again only if its file changed meanwhile.
  let { model, path, change, name, place, kept = null, keep = () => {}, options = null } = $props();

  const first = untrack(() => kept);
  const save = untrack(() => keep); // the tab's, as it was when this view was made for it
  let address = $state(first?.address ?? '');
  let details = $state(first?.details ?? '');
  let problem = $state(null); // { code, text } of the last read, when it failed
  let progress = $state(null); // { got, size } of the first read, while it goes on
  let root = $state(null);
  let picture = $state(null);

  const call = (type, fields) => model.call(type, fields);
  let wanted = null; // { at, count }: the file and the change to read
  let reading = false;
  let again = false;
  let retries = 0;
  let timer = null;
  let closed = false;

  $effect(() => {
    const at = path;
    const count = change;
    untrack(() => {
      if (wanted === null && first && first.path === at && first.change === count) { wanted = { at, count }; return; }
      wanted = { at, count };
      if (reading) again = true; else load();
    });
  });

  async function load() {
    reading = true;
    again = false;
    const { at, count } = wanted;
    const result = await readFileBytes(call, at, { onProgress: (got, size) => { if (!address && !closed) progress = { got, size }; } });
    if (closed) return;
    reading = false;
    progress = null;
    if (result.bytes) {
      const drawn = pictureFromBytes(result.bytes);
      if (drawn.src) {
        const before = address;
        address = drawn.src;
        details = `${drawn.format} · ${formatSize(result.size)}`;
        problem = null;
        retries = 0;
        save({ path: at, change: count, address, details });
        // The keyboard was given to the view before there was a picture to give it to.
        if (!before && root && document.activeElement === root) tick().then(() => picture?.focus());
      } else problem = { code: 'PICTURE', text: drawn.problem };
    } else {
      problem = { code: result.code, text: result.problem };
      // The workspace is starting, or the connection is away for a moment: asked again in a second, for up to half a minute.
      if (result.retry && retries < 30) {
        retries += 1;
        clearTimeout(timer);
        timer = setTimeout(() => { timer = null; if (!closed && !reading) load(); }, 1000);
      }
    }
    if (again && !closed) load();
  }
  onDestroy(() => { closed = true; clearTimeout(timer); });

  const sentence = text => `${text.charAt(0).toUpperCase()}${text.slice(1)}`;
  // What is said when there is no picture to show.
  const message = $derived.by(() => {
    if (!problem) return '';
    switch (problem.code) {
      case 'NOT_FOUND': return 'This file no longer exists.';
      case 'TOO_LARGE': return `This picture is larger than ${PICTURE_LIMIT / PIECE} MiB, so it is not shown here.`;
      case 'BAD_REQUEST': return 'This workspace cannot show pictures yet: it was set up before the IDE could. Ask your teacher to update it.';
      case 'CHANGING': case 'CONFLICT': return 'This picture is being written. It is shown when the program is done with it.';
      case 'UNAVAILABLE': return 'Your workspace is starting…';
      case 'OFFLINE': return 'The picture cannot be read now: the workspace is not connected. It is read again when the connection is back.';
      case 'BAD_PATH': return 'This is not a file.';
      default: return `This file cannot be shown as a picture: ${problem.text}.`;
    }
  });
  // What is said over a picture that could not be read again.
  const notice = $derived(!problem ? '' : problem.code === 'NOT_FOUND' ? 'This file no longer exists. The picture is the last one read.'
    : `${sentence(problem.text)}. The picture is the last one read.`);

  export function focus() { if (picture) picture.focus(); else root?.focus(); }
</script>
<div class="image" tabindex="-1" bind:this={root}>
  {#if address}
    {#if notice}<p class="notice" role="status">{notice}</p>{/if}
    <!-- A picture of pixels has the pixel inspector; a file that turned out to be an SVG has not. -->
    <div class="room"><PictureView bind:this={picture} {name} {address} {details} alt="Picture in {name}" {place} pixels={!address.startsWith('data:image/svg')} {options} /></div>
  {:else if problem}
    <p class="message" role="status">{message}</p>
  {:else}
    <div class="message" role="status">
      <p>Reading {name}…</p>
      <!-- A large picture over a slow connection takes seconds: how much of it has come. -->
      {#if progress && progress.size > PIECE}
        <progress max={progress.size} value={progress.got} aria-label="Reading {name}"></progress>
        <p class="amount">{formatSize(progress.got)} of {formatSize(progress.size)}</p>
      {/if}
    </div>
  {/if}
</div>
<style>
  .image { display: flex; flex-direction: column; height: 100%; min-height: 0; min-width: 0; background: var(--bg-raised); }
  .image:focus { outline: none; }
  .room { flex: 1 1 0; min-height: 0; }
  .notice { flex: none; margin: 0; padding: .45rem .75rem; background: var(--warn-fill); color: var(--warn-text); border-bottom: 1px solid var(--border-subtle); font-size: var(--text-sm); }
  .message { display: flex; flex-direction: column; align-items: center; gap: var(--space-2); margin: auto; padding: var(--space-4); color: var(--text-muted); text-align: center; }
  .message p { margin: 0; }
  progress { width: min(20rem, 80%); accent-color: var(--action-primary); }
  .amount { font-family: var(--font-mono); font-size: var(--text-sm); }
</style>
