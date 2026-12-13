<script>
  import Modal from './Modal.svelte';
  import RoomUses from './RoomUses.svelte';
  import Icon from '../../../../shared/theme/Icon.svelte';
  import RoomRemoval from './RoomRemoval.svelte';
  import RoomRemoved from './RoomRemoved.svelte';
  import { barParts, gigabyteFigure, gigabytes, inUse, megabytesOf, plural, removableOf, removalKey, removeContainers } from './room.js';
  // What is using the memory the server keeps for students' containers, and the removal of the containers nobody can use any more:
  // details, then a confirmation, then progress and the result, all in this dialog. `onRemove` removes one container.
  let { room, onRefresh, onRemove, onClose } = $props();
  const parts = $derived(room.known ? barParts(room) : []);
  const summary = $derived(room.known ? [...parts.map(part => `${part.containers} ${part.label.toLowerCase()}`), `room for ${room.free}`].join(', ') : '');
  const removable = $derived(removableOf(room));

  let stage = $state('details');
  // The tick stands for the containers it was given for: it goes away when the list changes.
  let tickedFor = $state('');
  const ticked = $derived(tickedFor !== '' && tickedFor === removalKey(removable));
  let total = $state(0), count = $state(0), size = $state(0);
  let result = $state.raw(null);
  const step = $derived(stage === 'confirm' && !removable.length ? 'details' : stage);

  function review() {
    tickedFor = '';
    stage = 'confirm';
  }
  async function remove() {
    const list = removable;
    total = list.length;
    size = megabytesOf(list);
    count = 0;
    result = null;
    stage = 'working';
    const done = await removeContainers(list, onRemove, at => { count = at; });
    await onRefresh();
    result = done;
    stage = 'done';
  }
  const subtitle = $derived({
    details: "Memory the server keeps for students' containers",
    confirm: `${plural(removable.length, 'container')} · ${gigabytes(megabytesOf(removable))}`,
    working: `${plural(total, 'container')} · ${gigabytes(size)}`,
    done: 'Finished',
  }[step]);
  const focused = node => node.focus({ preventScroll: true });
</script>
<Modal title={step === 'details' ? 'Room for workspaces' : 'Remove unused containers'} titleId="room-title" {subtitle} tone="deep" icon="server" width="580px" compact busy={step === 'working'} {onClose}>
  <div class="content">
    {#if step === 'confirm'}
      <RoomRemoval {room} {ticked} onTick={on => tickedFor = on ? removalKey(removable) : ''} />
    {:else if step === 'working' || step === 'done'}
      <RoomRemoved {room} {total} {count} result={step === 'done' ? result : null} />
    {:else if !room.known}
      <p class="note warning"><Icon name="warning" size={16} /><span>{room.problem}</span></p>
    {:else}
      <div class="tiles">
        <div class="tile free" class:none={!room.free}><b>{room.free}</b><small>more can start ({gigabytes(room.memory_mb)} each)</small></div>
        <div class="tile used"><b>{inUse(room)}</b><small>{inUse(room) === 1 ? 'container' : 'containers'} holding memory</small></div>
        <div class="tile"><b>{gigabyteFigure(room.budget_mb)} <span>GB</span></b><small>kept for workspaces</small></div>
      </div>
      <div>
        <div class="bar" role="img" aria-label={summary}>
          {#each parts as part (part.key)}<i class="bar-{part.key}" style:width="{part.percent}%"></i>{/each}
        </div>
        <ul class="legend">
          {#each parts as part (part.key)}<li><i class="bar-{part.key}"></i>{part.label} {part.containers}</li>{/each}
          <li><i class="bar-free"></i>Free {room.free}</li>
        </ul>
      </div>
      <RoomUses {room} />
      {#if removable.length}
        <div class="offer">
          <div><b>{plural(removable.length, 'container')} can be removed</b><small>That frees {gigabytes(megabytesOf(removable))}. Nobody can use {removable.length === 1 ? 'it' : 'them'} any more.</small></div>
          <button type="button" class="review" onclick={review}>Remove…</button>
        </div>
      {/if}
      {#if !removable.length}
        <p class="note"><Icon name="info" size={16} /><span>{room.finished.containers ? 'Finished students’ containers give their memory back within moments.' : 'Finished students’ containers are not listed: they no longer hold memory.'}</span></p>
      {/if}
    {/if}
  </div>
  {#snippet footer()}
    <div class="foot" class:end={step === 'confirm' || step === 'working'}>
      {#if step === 'confirm'}
        <button type="button" class="refresh" onclick={() => stage = 'details'}>Back</button>
        <button type="button" class="primary" disabled={!ticked} onclick={remove}>Remove {plural(removable.length, 'container')}</button>
      {:else if step === 'working'}
        <button type="button" class="primary" disabled>Removing…</button>
      {:else if step === 'done'}
        <button type="button" class="refresh" onclick={() => stage = 'details'}>Show what is using it</button>
        <button type="button" class="primary" onclick={onClose} use:focused>Close</button>
      {:else}
        <button type="button" class="refresh" onclick={onRefresh}><Icon name="refresh" size={16} />Refresh</button>
        <button type="button" class="primary" onclick={onClose}>Close</button>
      {/if}
    </div>
  {/snippet}
</Modal>
<style>
  p, ul { margin: 0; }
  ul { padding: 0; list-style: none; }
  .content { display: flex; flex-direction: column; gap: 1rem; padding: 1.1rem; }

  /* Three figures: the room left (green, or the alert when there is none), what holds memory, and the budget. */
  .tiles { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .6rem; }
  .tile { min-width: 0; padding: .6rem .7rem; border: 1px solid var(--border-subtle); border-top: 4px solid var(--action-primary); border-radius: 10px; background: var(--bg-primary); }
  .tile b { display: block; font-family: var(--font-mono); font-size: 1.6rem; overflow-wrap: anywhere; }
  .tile b span { font-size: 1rem; }
  .tile small { color: var(--text-main); font-size: .82rem; }
  .tile.free { border-color: var(--ok-border); border-top-color: var(--ok); background: var(--ok-fill); }
  .tile.free b, .tile.free small { color: var(--ok-text); }
  .tile.used, .tile.free.none { border-color: var(--alert-border); border-top-color: var(--alert); background: var(--alert-fill); }
  .tile.used b, .tile.used small, .tile.free.none b, .tile.free.none small { color: var(--alert-text); }

  .bar { display: flex; height: 14px; overflow: hidden; border-radius: 7px; background: var(--bg-secondary); }
  .bar i { display: block; height: 100%; }
  .legend { display: flex; flex-wrap: wrap; gap: .3rem 1rem; margin-top: .45rem; font-size: .8rem; }
  .legend li { display: flex; align-items: center; gap: .35rem; }
  .legend i { width: 10px; height: 10px; border-radius: 3px; }
  .bar-working { background: var(--action-primary); }
  .bar-failed { background: var(--alert); }
  .bar-finished { background: var(--success-badge); }
  .bar-leftover { background: var(--warn); }
  .legend .bar-free { background: var(--bg-secondary); border: 1px solid var(--border-subtle); }

  .note { display: flex; align-items: flex-start; gap: .55rem; padding: .6rem .75rem; border: 1px solid var(--action-border); border-left: 4px solid var(--action-primary); border-radius: 9px; background: var(--hover-fill); color: var(--action-hover); font-size: .86rem; }
  .note.warning { border-color: var(--warn-border); border-left-color: var(--warn); background: var(--warn-fill); color: var(--warn-text); }
  .note :global(svg) { flex: none; margin-top: .15rem; }

  .foot { display: flex; align-items: center; justify-content: space-between; gap: .6rem; }
  .foot button { display: inline-flex; align-items: center; justify-content: center; gap: .45rem; min-height: 40px; margin: 0; padding: 0 1.1rem; border-radius: 9px; font-weight: 700; }
  .foot.end { justify-content: flex-end; }
  .refresh { background: var(--transparent); }
  .offer { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: .6rem 1rem; padding: .65rem .75rem; border: 1px solid var(--action-border); border-left: 4px solid var(--action-primary); border-radius: 9px; background: var(--hover-fill); }
  .offer b { display: block; }
  .offer small { display: block; font-size: .84rem; }
  .review { min-height: 40px; margin: 0; padding: 0 1.1rem; border-color: var(--action-border); border-radius: 9px; background: var(--bg-raised); color: var(--action-hover); font-weight: 700; }

  @media (max-width: 520px) {
    .tiles { grid-template-columns: minmax(0, 1fr); }
    .foot { flex-direction: column-reverse; align-items: stretch; }
  }
</style>
