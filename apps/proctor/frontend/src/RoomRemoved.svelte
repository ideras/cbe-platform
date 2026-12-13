<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { inUse, plural } from './room.js';
  // The progress of a removal and, once `result` is there, what became of it. `room` is read again before the result is shown.
  let { room, total, count, result } = $props();
</script>
{#if !result}
  <div class="progress" aria-live="polite">
    <div class="head"><span>Removing containers…</span><b>{count} / {total}</b></div>
    <div class="track"><i class="fill-bar" style:width="{total ? count / total * 100 : 0}%"></i></div>
  </div>
  <p class="note"><Icon name="info" size={16} /><span>Saving a student’s files takes a few seconds. Exams in progress are not affected.</span></p>
{:else}
  <div class="done" role="status">
    <Icon name="done" size={26} />
    <div><b>{plural(result.removed, 'container')} removed</b>{#if room.known}<span>Room for {room.free} more.</span>{/if}</div>
  </div>
  <div class="tiles">
    <div class="tile removed"><b>{result.removed}</b><small>removed</small></div>
    <div class="tile"><b>{result.saved}</b><small>final {result.saved === 1 ? 'submission' : 'submissions'} saved</small></div>
    {#if room.known}<div class="tile"><b>{inUse(room)}</b><small>kept</small></div>{/if}
  </div>
  {#if result.problem}
    <p class="note problem" role="alert"><Icon name="error" size={16} /><span><b>{plural(result.untried, 'container')} not tried:</b> {result.problem}</span></p>
  {/if}
  {#if result.kept.length}
    <div class="note warning">
      <Icon name="warning" size={16} />
      <div>
        <b>{result.kept.length} {result.kept.length === 1 ? 'container was' : 'containers were'} kept.</b>
        <ul>
          {#each result.kept as item (item.session)}
            <li>{[item.who, item.exam].filter(Boolean).join(' · ') || 'Left over'}: {item.reason}<br><span>To remove it anyway and lose its files, on the server: <code>sudo cbe-portalctl container remove {item.session}</code></span></li>
          {/each}
        </ul>
      </div>
    </div>
  {/if}
{/if}
<style>
  p, ul { margin: 0; }
  .progress { display: grid; gap: .5rem; }
  .head { display: flex; justify-content: space-between; gap: 1rem; }
  .head b { font-family: var(--font-mono); }
  .track { height: 12px; overflow: hidden; border-radius: 6px; background: var(--bg-secondary); }
  .fill-bar { display: block; height: 100%; background: linear-gradient(90deg, var(--action-primary), var(--accent-cyan)); }
  .done { display: flex; align-items: center; gap: .7rem; padding: .8rem .9rem; border: 1px solid var(--ok-border); border-left: 5px solid var(--ok); border-radius: 10px; background: var(--ok-fill); color: var(--ok-text); }
  .done b { display: block; font-size: 1.05rem; }
  .tiles { display: grid; grid-template-columns: repeat(auto-fit, minmax(8rem, 1fr)); gap: .6rem; }
  .tile { min-width: 0; padding: .6rem .7rem; border: 1px solid var(--border-subtle); border-top: 4px solid var(--action-primary); border-radius: 10px; background: var(--bg-primary); }
  .tile b { display: block; font-family: var(--font-mono); font-size: 1.6rem; }
  .tile small { font-size: .82rem; }
  .tile.removed { border-color: var(--ok-border); border-top-color: var(--ok); background: var(--ok-fill); color: var(--ok-text); }
  .note { display: flex; align-items: flex-start; gap: .55rem; padding: .6rem .75rem; border: 1px solid var(--action-border); border-left: 4px solid var(--action-primary); border-radius: 9px; background: var(--hover-fill); color: var(--action-hover); font-size: .86rem; overflow-wrap: anywhere; }
  .note.warning { border-color: var(--warn-border); border-left-color: var(--warn); background: var(--warn-fill); color: var(--warn-text); }
  .note.problem { border-color: var(--alert-border); border-left-color: var(--alert); background: var(--alert-fill); color: var(--alert-text); }
  .note :global(svg) { flex: none; margin-top: .15rem; }
  ul { padding: 0 0 0 1rem; }
  li { margin-top: .35rem; }
  code { padding: .05rem .35rem; border: 1px solid var(--border-subtle); border-radius: 5px; background: var(--bg-raised); color: var(--text-main); font-family: var(--font-mono); font-size: .8rem; }
</style>
