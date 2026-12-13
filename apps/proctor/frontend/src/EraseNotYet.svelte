<script>
  import ImpactRows from './ImpactRows.svelte';
  import { counted, eraseBlocked } from './erase.js';
  // Why an exam's student work cannot be erased yet, or that there is none.
  let { preview } = $props();
  const blocked = $derived(eraseBlocked(preview));
  const check = (ready, yes, no) => ready ? ['kept', 'check', '', yes] : ['note', 'warning', '', no];
  const checks = $derived([
    check(!preview.published, 'The exam is closed to logins', 'The exam is published · close admission first'),
    check(!preview.working, 'No student is still working', `${counted(preview.working, 'student')} still working · wait until they finish`),
    check(!preview.grading, 'No grading is running', `${counted(preview.grading, 'submission')} being graded · wait until they end`),
    check(!preview.unsaved, 'Every workspace is saved', `${counted(preview.unsaved, 'workspace')} not saved yet · the server keeps trying`),
  ]);
</script>

{#if blocked}
  <p class="callout warning" role="alert"><strong>This exam’s work cannot be erased yet.</strong> Nothing was changed.</p>
  <ImpactRows rows={checks} label="What has to be finished" />
{:else}
  <p role="status">No student of this exam has files, saved history or recordings to erase.</p>
{/if}

<style>
  p { margin: 0; }
</style>
