<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { localDay } from './dates.js';
  // What the review shows where a student's files and recordings were: that they were erased, and what is still there.
  let { at } = $props();
</script>

<div class="erased">
  <Icon name="eraser" size={26} />
  <strong>Files erased on {localDay(at)}</strong>
  <p>The files, saved history and terminal recordings of this exam were erased. The grade, test results, events and screenshots are still here.</p>
</div>

<style>
  .erased { display: flex; flex-direction: column; align-items: center; gap: .4rem; padding: 1.6rem 1rem; border: 1px dashed var(--border-subtle); border-radius: 10px; background: var(--bg-primary); color: var(--text-main); text-align: center; }
  .erased :global(svg) { color: var(--text-muted); }
  p { max-width: 34rem; margin: 0; color: var(--text-muted); font-size: .85rem; }
</style>
