<script>
  import PurgeDialog from './PurgeDialog.svelte';
  import DeleteExamDialog from './DeleteExamDialog.svelte';
  import EraseWorkDialog from './EraseWorkDialog.svelte';
  // The dialog of the one irreversible thing being asked of an exam of the class: purging its screenshots, deleting it or erasing
  // its students' work. `removal` is { kind, exam } with the exam it was opened for, or null.
  let { removal = $bindable(null), exams, className, server, downloadNote, onDownload, onPurged, onDeleted, onErased, onChanged } = $props();
  // The exam as the server reports it now, or null once it is gone.
  const live = $derived(exams.find(exam => exam.exam_id === removal?.exam.exam_id) ?? null);
  const close = () => removal = null;
</script>

{#if removal?.kind === 'purge'}
  <PurgeDialog exam={removal.exam} onClose={close} {onPurged} onFailed={onChanged} />
{:else if removal?.kind === 'delete'}
  <DeleteExamDialog exam={removal.exam} {live} {className} {server} {downloadNote} {onDownload} onClose={close} {onDeleted} onFailed={onChanged} />
{:else if removal?.kind === 'erase'}
  <EraseWorkDialog exam={removal.exam} {className} {server} onClose={close} {onErased} onFailed={onChanged} />
{/if}
