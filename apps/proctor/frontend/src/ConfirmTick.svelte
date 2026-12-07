<script>
  // A deliberate tick before an irreversible act (deleting an exam, purging its screenshots), drawn in the alarm colors. The real
  // checkbox stays in the label, invisible, so the keyboard and screen readers keep a control; .box is what is drawn.
  import Icon from '../../../../shared/theme/Icon.svelte';

  let { checked = $bindable(false), disabled = false, onchange, children } = $props();
</script>

<label class="confirm" class:checked class:locked={disabled}>
  <input type="checkbox" bind:checked {disabled} {onchange} />
  <span class="box"><Icon name="check" size={14} /></span>
  <span>{@render children()}</span>
</label>

<style>
  .confirm { position: relative; display: flex; align-items: flex-start; gap: .65rem; font-size: .9rem; font-weight: 600; cursor: pointer; user-select: none; }
  .confirm.locked { cursor: default; }
  .confirm input { position: absolute; width: 20px; height: 20px; margin: 0; opacity: 0; pointer-events: none; }
  .box { display: grid; place-items: center; flex: none; width: 20px; height: 20px; margin-top: .08rem; border: 2px solid var(--text-muted); border-radius: 5px; color: var(--transparent); transition: background-color .15s, border-color .15s, color .15s; }
  .confirm:has(input:focus-visible) .box { box-shadow: 0 0 0 3px var(--alert-halo); }
  .confirm.checked { color: var(--alert-text); }
  .confirm.checked .box { border-color: var(--alert-strong); background: var(--alert-strong); color: var(--paper); }
</style>
