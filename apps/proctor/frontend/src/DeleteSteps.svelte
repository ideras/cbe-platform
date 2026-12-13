<script>
  import { tick } from 'svelte';
  import ConfirmTick from './ConfirmTick.svelte';
  import ExamCodeField from './ExamCodeField.svelte';
  import KeepCopies from './KeepCopies.svelte';
  import Icon from '../../../../shared/theme/Icon.svelte';
  // The two acts that unlock deleting an exam students took: the tick that its work was downloaded, and then the exam's code.
  let { workspace, erased, saved, code, matches, locked, note, downloaded = $bindable(), typed = $bindable(), onDownload, onBatch } = $props();
  let codeField = $state(null);

  // Unticking the download takes the typed code back, so the two acts always happen in order; ticking moves on to the field.
  async function downloadedChanged(event) {
    downloaded = event.currentTarget.checked;
    if (!downloaded) { typed = ''; return; }
    await tick();
    codeField?.focus();
  }
</script>

<div class="step" class:done={downloaded}>
  <span class="num">1</span>
  <div class="body">
    {#if workspace}<KeepCopies {saved} disabled={locked} onBatch={erased ? undefined : onBatch} onGrades={onDownload} />{/if}
    <ConfirmTick checked={downloaded} disabled={locked} onchange={downloadedChanged}>{workspace ? 'I have downloaded what I want to keep.' : 'I have downloaded the submissions for this exam.'}</ConfirmTick>
    {#if !workspace}<button type="button" class="link-btn" disabled={locked} onclick={onDownload}><Icon name="download" size={13} />Not yet? Download submissions…</button>{/if}
    {#if note}<p class="note"><Icon name="check" size={13} /><span>{note}</span></p>{/if}
  </div>
</div>
<div class="step" class:locked={!downloaded} class:done={matches}>
  <span class="num">2</span>
  <div class="body">
    <ExamCodeField bind:this={codeField} bind:value={typed} {code} id="delete-code" disabled={!downloaded || locked} />
  </div>
</div>

<style>
  p { margin: 0; overflow-wrap: anywhere; }
  .step { display: flex; align-items: flex-start; gap: .6rem; }
  .num { display: grid; place-items: center; flex: none; width: 22px; height: 22px; margin-top: .05rem; border-radius: 50%; background: var(--bg-secondary); color: var(--text-main); font-size: .72rem; font-weight: 700; transition: background-color .15s, color .15s; }
  .step.done .num { background: var(--alert-strong); color: var(--paper); }
  .step.locked { opacity: .55; }
  .body { display: flex; flex: 1; flex-direction: column; gap: .4rem; min-width: 0; }
  .link-btn { display: inline-flex; align-items: center; gap: .35rem; width: fit-content; min-height: 0; margin: 0; padding: 0; border: 0; border-radius: 4px; background: var(--transparent); box-shadow: none; color: var(--action-hover); font-size: .8rem; font-weight: 600; }
  .link-btn:hover:not(:disabled) { background: var(--transparent); color: var(--action-primary); text-decoration: underline; }
  .link-btn:disabled { background: var(--transparent); color: var(--muted-dot); }
  .note { display: flex; align-items: flex-start; gap: .35rem; color: var(--ok-text); font-size: .8rem; }
  .note :global(svg) { margin-top: .15rem; }
</style>
