<script>
  import ImpactRows from './ImpactRows.svelte';
  import { counted } from './erase.js';
  import { sizeText } from './workspace.js';
  // What an erasure did, what is still there, and that the proctor's own copies still hold the work.
  let { title, result } = $props();
  const rows = $derived([
    ['kept', 'check', 'Still here', 'Grades and test results, the event log and screenshots.'],
    ['note', 'warning', 'Your copies', 'Your downloads and backups still hold student work. Delete them when you no longer need them.'],
  ]);
</script>

<p role="status"><strong>Student work erased.</strong><br />{title} · {counted(result.students, 'student')} · {sizeText(result.bytes)} freed</p>
{#if result.pending > 0}
  <p role="alert">{counted(result.pending, 'item')} could not be removed from the server yet. The work can no longer be seen or downloaded; the server keeps trying to remove it.</p>
{/if}
<ImpactRows {rows} />

<style>
  p { margin: 0; overflow-wrap: anywhere; }
</style>
