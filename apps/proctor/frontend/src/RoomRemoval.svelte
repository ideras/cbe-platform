<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { keptRow, megabytesOf, removableOf, removalGroups, roomAfter } from './room.js';
  // The confirmation: what the room is now and after, what goes, what is saved first and what stays, and one tick that names the count.
  let { room, ticked, onTick } = $props();
  const list = $derived(removableOf(room));
  const after = $derived(roomAfter(room, list));
  const kept = $derived(keptRow(room));
  const marks = { gone: 'close', saved: 'check' };
  // The keyboard starts on the tick, without scrolling the figures above it out of view.
  const focused = node => node.focus({ preventScroll: true });
</script>
<div class="change">
  <div><small>Now</small><b>Room for {room.free} more</b></div>
  <Icon name="arrowRight" size={20} />
  <div class="after"><small>After</small><b>Room for {after} more</b></div>
  <span class="chip" title="{megabytesOf(list)} MB">+{after - room.free}</span>
</div>
<ul class="impacts" aria-label="What happens">
  {#each removalGroups(room) as group (group.key)}
    <li class={group.tone}>
      <span class="mark" aria-hidden="true"><Icon name={marks[group.tone]} size={14} /></span>
      <div><b>{group.title}</b><small>{group.text}</small>{#if group.who.length}<small class="who">{#each group.who as who}<span>{who}</span>{/each}</small>{/if}</div>
      <span class="n">{group.count}</span>
    </li>
  {/each}
  <li class="kept">
    <span class="mark" aria-hidden="true"><Icon name="info" size={14} /></span>
    <div><b>Not touched</b><small>{kept.text}</small></div>
    <span class="n">{kept.count}</span>
  </li>
</ul>
<label class="confirm" class:checked={ticked}>
  <input type="checkbox" checked={ticked} onchange={event => onTick(event.currentTarget.checked)} use:focused />
  <span class="box"><Icon name="check" size={14} /></span>
  <span>I confirm removing <strong>{list.length} {list.length === 1 ? 'container' : 'containers'}</strong>.</span>
</label>
<style>
  .change { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem 1rem; padding: .7rem .85rem; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-primary); }
  .change :global(svg) { color: var(--accent-cyan); }
  .change small { display: block; font-size: .68rem; font-weight: 700; letter-spacing: .08em; text-transform: uppercase; }
  .change b { font-size: 1.05rem; }
  .after b { color: var(--action-hover); }
  .chip { margin-left: auto; padding: .15rem .6rem; border-radius: 999px; background: var(--warn-fill); color: var(--warn-text); font-family: var(--font-mono); font-size: .8rem; font-weight: 700; }
  .impacts { display: grid; gap: .4rem; margin: 0; padding: 0; list-style: none; }
  li { display: grid; grid-template-columns: 24px minmax(0, 1fr) auto; align-items: start; gap: .2rem .65rem; padding: .55rem .7rem; border-radius: 9px; overflow-wrap: anywhere; }
  .mark { display: grid; place-items: center; width: 24px; height: 24px; border-radius: 50%; }
  b { display: block; }
  small { display: block; font-size: .82rem; }
  .who { margin-top: .15rem; font-family: var(--font-mono); font-size: .78rem; }
  .who span { display: block; }
  .n { font-family: var(--font-mono); font-weight: 700; }
  li.gone { background: var(--alert-fill); color: var(--alert-text); }
  .gone .mark { background: var(--alert-text); color: var(--alert-fill); }
  li.saved { background: var(--ok-fill); color: var(--ok-text); }
  .saved .mark { background: var(--ok-text); color: var(--ok-fill); }
  li.kept { background: var(--hover-fill); }
  .kept .mark { background: var(--action-hover); color: var(--hover-fill); }
  .confirm { position: relative; display: flex; align-items: center; gap: .65rem; margin: 0; padding: .65rem .8rem; border: 1px solid var(--border-subtle); border-left: 4px solid var(--warn); border-radius: 9px; background: var(--bg-primary); font-size: .92rem; font-weight: 600; cursor: pointer; user-select: none; }
  .confirm:hover { background: var(--hover-fill); }
  .confirm input { position: absolute; width: 20px; height: 20px; margin: 0; opacity: 0; pointer-events: none; }
  .confirm strong { color: inherit; }
  .box { display: grid; place-items: center; flex: none; width: 20px; height: 20px; border: 2px solid var(--text-muted); border-radius: 5px; color: var(--transparent); }
  .confirm:has(input:focus-visible) .box { box-shadow: 0 0 0 3px var(--focus-halo-strong); }
  .confirm.checked { border-left-color: var(--ok); background: var(--ok-fill); color: var(--ok-text); }
  .confirm.checked .box { border-color: var(--ok-text); background: var(--ok-text); color: var(--ok-fill); }
</style>
