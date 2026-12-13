<script>
  import { tick } from 'svelte';
  import ConfirmTick from './ConfirmTick.svelte';
  import KeepCopies from './KeepCopies.svelte';
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { nameMatches } from './erase.js';
  // The two acts that unlock erasing: the tick that what is wanted was downloaded (with the way to do it beside it), and then the
  // exam's name, typed by hand.
  let { name, saved, locked, downloaded = $bindable(), typed = $bindable(), onBatch } = $props();
  let field = $state(null);
  const matches = $derived(nameMatches(typed, name));

  // Unticking takes the typed name back, so the two acts always happen in order; ticking moves on to the field.
  async function downloadedChanged(event) {
    downloaded = event.currentTarget.checked;
    if (!downloaded) { typed = ''; return; }
    await tick();
    field?.focus();
  }
</script>

<div class="gate">
  <div class="title">Before you continue</div>
  <div class="step" class:done={downloaded}>
    <span class="num">1</span>
    <div class="body">
      <KeepCopies {saved} disabled={locked} {onBatch} />
      <ConfirmTick checked={downloaded} disabled={locked} onchange={downloadedChanged}>I have downloaded what I want to keep.</ConfirmTick>
    </div>
  </div>
  <div class="step" class:locked={!downloaded} class:done={matches}>
    <span class="num">2</span>
    <div class="body">
      <label for="erase-name">Type the exam’s name, <code>{name}</code></label>
      <div class="row">
        <input id="erase-name" class:match={matches} bind:this={field} bind:value={typed} type="text" autocomplete="off" spellcheck="false"
          disabled={!downloaded || locked} onpaste={event => event.preventDefault()} ondrop={event => event.preventDefault()} />
        <span class="state" class:on={matches} aria-hidden="true"><Icon name="check" size={13} /></span>
      </div>
    </div>
  </div>
</div>

<style>
  .gate { display: flex; flex-direction: column; gap: .8rem; padding: .85rem; border: 1px dashed var(--alert-border); border-radius: 12px; background: var(--bg-primary); }
  .title { color: var(--alert-text); font-size: .72rem; font-weight: 700; letter-spacing: .08em; text-transform: uppercase; }
  .step { display: flex; align-items: flex-start; gap: .6rem; }
  .num { display: grid; place-items: center; flex: none; width: 22px; height: 22px; margin-top: .05rem; border-radius: 50%; background: var(--bg-secondary); color: var(--text-main); font-size: .72rem; font-weight: 700; }
  .step.done .num { background: var(--alert-strong); color: var(--paper); }
  .step.locked { opacity: .55; }
  .body { display: flex; flex: 1; flex-direction: column; gap: .45rem; min-width: 0; }
  label { color: var(--text-muted); font-size: .85rem; overflow-wrap: anywhere; }
  code { padding: .05rem .3rem; border-radius: 4px; background: var(--alert-fill); color: var(--alert-text); font-weight: 700; user-select: none; }
  .row { display: flex; align-items: center; gap: .5rem; }
  input { flex: 1; min-width: 0; height: 40px; padding: 0 .75rem; border-radius: 9px; background: var(--bg-raised); }
  input:focus-visible { border-color: var(--alert); box-shadow: 0 0 0 3px var(--alert-halo); }
  input.match { border-color: var(--alert); background: var(--alert-fill); color: var(--alert-text); }
  input:disabled { background: var(--bg-secondary); }
  .state { display: grid; place-items: center; flex: none; width: 24px; height: 24px; border-radius: 50%; color: var(--transparent); }
  .state.on { background: var(--alert-strong); color: var(--paper); }
</style>
