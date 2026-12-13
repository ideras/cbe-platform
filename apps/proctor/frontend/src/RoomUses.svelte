<script>
  import { gigabytes, plural, useLine } from './room.js';
  // What holds the memory: each exam's containers, and those left over from exams that were deleted. Where the dialog cannot remove the
  // left over ones (an older server, or a database that knows no workspace), the command that does is named.
  let { room } = $props();
  const removable = $derived((room.unused ?? []).some(item => item.kind === 'leftover'));
</script>
<section aria-label="What is using it">
  <h3>What is using it</h3>
  <ul>
    {#each room.uses as use (use.exam_id)}
      <li><div><b>{use.title}</b><small>{useLine(use)}</small></div><span class="size">{gigabytes(use.memory_mb)}</span></li>
    {/each}
    {#if room.leftover.containers}
      <li class="left"><div><b>Left over from deleted exams</b><small>{plural(room.leftover.containers, 'container')} nothing needs{#if !removable}. To free the memory, on the server: <code>sudo cbe-portalctl container prune</code>{/if}</small></div><span class="size">{gigabytes(room.leftover.memory_mb)}</span></li>
    {/if}
    {#if !room.uses.length && !room.leftover.containers}<li class="nothing">Nothing is using it.</li>{/if}
  </ul>
</section>
<style>
  h3 { margin: 0 0 .45rem; color: var(--action-primary); font-size: .72rem; font-weight: 700; letter-spacing: .08em; text-transform: uppercase; }
  ul { display: grid; gap: .4rem; margin: 0; padding: 0; list-style: none; }
  li { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: .2rem .8rem; padding: .55rem .75rem; border: 1px solid var(--border-subtle); border-left: 4px solid var(--action-primary); border-radius: 9px; overflow-wrap: anywhere; }
  b { display: block; }
  small { display: block; font-size: .8rem; }
  .size { font-family: var(--font-mono); font-size: .9rem; font-weight: 700; white-space: nowrap; }
  li.left { border-color: var(--warn-border); border-left-color: var(--warn); background: var(--warn-fill); color: var(--warn-text); }
  li.nothing { display: block; border-left-color: var(--border-subtle); }
  code { padding: .05rem .35rem; border: 1px solid var(--border-subtle); border-radius: 5px; background: var(--bg-raised); color: var(--text-main); font-family: var(--font-mono); font-size: .82rem; }
</style>
