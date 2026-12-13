<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { capacity, inUse, roomLevel, roomWarning, usedShare } from './room.js';
  // The sidebar's card: how many more workspaces can start. Clicking it opens what is using the memory.
  let { room, onOpen } = $props();
  const level = $derived(roomLevel(room));
  const warning = $derived(room.known ? roomWarning(room) : '');
</script>
<button type="button" class="room {level}" aria-haspopup="dialog" onclick={onOpen}>
  <span class="head">Workspaces<Icon name="chevron" size={14} /></span>
  {#if level === 'unknown'}
    <span class="big">Room unknown</span>
    <span class="sub">The server cannot ask its workspace runner.</span>
  {:else}
    <span class="big">{#if room.free}Room for <b>{room.free}</b> more{:else}No room left{/if}</span>
    <span class="bar" aria-hidden="true"><i style:width="{usedShare(room)}%"></i></span>
    <span class="sub">{inUse(room)} of {capacity(room)} in use</span>
    {#if warning}<span class="flag"><Icon name="warning" size={14} />{warning}</span>{/if}
  {/if}
</button>
<style>
  .room { display: grid; gap: .45rem; width: 100%; margin: 0; padding: .7rem .9rem; border: 1px solid var(--side-border); border-radius: 10px; background: var(--side-hover); color: var(--side-text); font-weight: 400; text-align: left; box-shadow: none; }
  .room:hover:not(:disabled) { background: var(--side-active); border-color: var(--side-border); color: var(--side-text); }
  .room:focus-visible { outline: 2px solid var(--accent-cyan-soft); outline-offset: -2px; box-shadow: none; }
  .room.low, .room.low:hover:not(:disabled) { border-color: var(--warn); }
  .room.full, .room.full:hover:not(:disabled) { border-color: var(--alert); }
  .head { display: flex; align-items: center; justify-content: space-between; gap: .5rem; color: var(--side-text-dim); font-size: .68rem; font-weight: 700; letter-spacing: .1em; text-transform: uppercase; }
  .big { display: flex; flex-wrap: wrap; align-items: baseline; gap: .45rem; color: var(--on-dark); font-weight: 700; line-height: 1.2; }
  .big b { font-family: var(--font-mono); font-size: 1.6rem; }
  .bar { display: block; height: 6px; overflow: hidden; border-radius: 3px; background: var(--side-active); }
  .bar i { display: block; height: 100%; background: var(--accent-cyan-soft); }
  .low .bar i { background: var(--warn); }
  .full .bar i { background: var(--alert); }
  .sub { color: var(--side-text-dim); font-size: .78rem; }
  .flag { display: flex; align-items: flex-start; gap: .4rem; padding: .35rem .5rem; border-radius: 7px; background: var(--warn-fill); color: var(--warn-text); font-size: .78rem; font-weight: 600; }
  .full .flag { background: var(--alert-fill); color: var(--alert-text); }
  .flag :global(svg) { flex: none; margin-top: .1rem; }
</style>
