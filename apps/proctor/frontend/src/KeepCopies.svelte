<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  // The copies a proctor can keep of a workspace exam before its students' work is destroyed, and what has been written of them.
  // `saved` holds the result of each download made here, by kind; the grade sheet's note is told by whoever shows this. Without
  // onBatch the students' files were already erased, and only the grade sheet is left.
  let { saved = {}, disabled = false, onBatch, onGrades } = $props();
  const kinds = $derived(onBatch ? [['files', 'Student files'], ['reports', 'Evaluation reports']] : []);
  const summary = result => [`${result.written} written`, result.skipped > 0 && `${result.skipped} skipped`, result.failed > 0 && `${result.failed} failed`].filter(Boolean).join(', ');
</script>

<div class="copies">
  {#each kinds as [kind, label]}
    <button type="button" class="outline" {disabled} onclick={() => onBatch(kind)}><Icon name="download" size={14} />{label}…</button>
  {/each}
  {#if onGrades}<button type="button" class="outline" {disabled} onclick={onGrades}><Icon name="download" size={14} />Grades (CSV)…</button>{/if}
</div>
{#each kinds as [kind, label]}
  {#if saved[kind]}
    <p class="saved" class:failed={saved[kind].failed > 0}><Icon name={saved[kind].failed > 0 ? 'warning' : 'check'} size={13} /><span>{label}: {summary(saved[kind])} in {saved[kind].folder}</span></p>
  {/if}
{/each}
<p class="limit">{onBatch ? 'Downloads get each student’s latest submission only. Saved history and terminal recordings cannot be downloaded.' : 'The students’ files and recordings were already erased; the grades are what is left to download.'}</p>

<style>
  p { margin: 0; overflow-wrap: anywhere; }
  .copies { display: flex; flex-wrap: wrap; gap: .4rem; }
  .copies button { display: inline-flex; align-items: center; gap: .35rem; min-height: 34px; margin: 0; padding: .2rem .7rem; font-size: .82rem; font-weight: 700; }
  .copies button:not(:disabled) { background: var(--bg-raised); color: var(--action-hover); border-color: var(--action-border); }
  .copies button:hover:not(:disabled) { background: var(--selection-fill); }
  .saved { display: flex; align-items: flex-start; gap: .35rem; color: var(--ok-text); font-size: .8rem; }
  .saved.failed { color: var(--alert-text); }
  .saved :global(svg) { flex: none; margin-top: .15rem; }
  .limit { color: var(--text-muted); font-size: .8rem; }
</style>
