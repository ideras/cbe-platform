<script>
  import { onMount, tick } from 'svelte';
  import * as api from '$proctor-api';
  import Modal from './Modal.svelte';
  import EraseImpact from './EraseImpact.svelte';
  import EraseGate from './EraseGate.svelte';
  import EraseNotYet from './EraseNotYet.svelte';
  import EraseDone from './EraseDone.svelte';
  import WorkspaceDownloadDialog from './WorkspaceDownloadDialog.svelte';
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { counted, eraseBlocked, nameMatches } from './erase.js';
  // Erasing the files, saved history and terminal recordings of a finished workspace exam; its grades stay. It cannot be undone, so
  // it is gated like deleting an exam: the server's own count of what goes, a tick that what is wanted was downloaded, and the
  // exam's name typed by hand. The safe button has the first focus and nothing can be closed while the server works.
  let { exam, className = '', server = '', onClose, onErased, onFailed } = $props();

  let preview = $state.raw(null);
  // form, erasing or done.
  let stage = $state('form');
  let result = $state.raw(null);
  let problem = $state('');
  let downloaded = $state(false);
  let typed = $state('');
  // The download of the students' files or reports that is open, and what each one wrote.
  let batch = $state.raw(null);
  let saved = $state({});
  let keep = $state(null);

  const busy = $derived(stage === 'erasing');
  const done = $derived(stage === 'done');
  // Whether there is something to erase now: otherwise the dialog only says why not.
  const erasable = $derived(!!preview && !eraseBlocked(preview) && preview.students > 0);
  const unlocked = $derived(erasable && stage === 'form' && downloaded && nameMatches(typed, exam.title));

  async function read() {
    try {
      preview = await api.WorkspaceErasePreview(exam.exam_id);
    } catch (err) {
      preview = null;
      problem = String(err);
    }
    // The footer's buttons change with what was read: the safe one takes the focus.
    await tick();
    keep?.focus();
  }
  // The dialog is open once Modal has mounted, which is before this component's own mount.
  onMount(() => { keep?.focus(); read(); });

  async function erase() {
    if (!unlocked) return;
    problem = '';
    stage = 'erasing';
    try {
      result = await api.EraseWorkspaceExam(exam.exam_id, preview.students, true);
    } catch (err) {
      // What was confirmed may no longer be so: read it again and ask again.
      problem = String(err);
      stage = 'form';
      downloaded = false;
      typed = '';
      await read();
      onFailed?.();
      return;
    }
    stage = 'done';
    onErased?.(result);
  }
</script>
<Modal title="Erase student work" eyebrow="Cannot be undone" subtitle={`${exam.title} · ${className}`} titleId="erase-work-title" tone="deep alarm" icon="eraser" width="580px" compact {busy} {onClose}>
  <form id="erase-work" onsubmit={event => { event.preventDefault(); erase(); }}>
    {#if done}
      <EraseDone title={exam.title} {result} />
    {:else if erasable}
      <EraseImpact {preview} />
      <EraseGate name={exam.title} {saved} locked={busy} bind:downloaded bind:typed
        onBatch={kind => batch = { kind, examId: exam.exam_id, server, title: `${exam.title} · ${className}` }} />
      {#if busy}
        <p class="running">Erasing the work of {counted(preview.students, 'student')}… Keep this window open.</p>
        <progress aria-label="Erasing student work"></progress>
      {/if}
    {:else if preview}
      <EraseNotYet {preview} />
    {:else if !problem}
      <p role="status">Reading what would be erased…</p>
    {/if}
    {#if problem}<p role="alert">{problem}</p>{/if}
  </form>
  {#snippet footer()}
    <div class="actions">
      {#if done || !erasable}
        <button type="button" class="primary" bind:this={keep} onclick={onClose}>Close</button>
      {:else}
        <button type="button" class="primary" bind:this={keep} disabled={busy} onclick={onClose}>Keep files</button>
        <button type="submit" form="erase-work" class="solid-danger" disabled={!unlocked}>
          <Icon name="eraser" size={16} />
          <span>{busy ? 'Erasing…' : `Erase work of ${counted(preview.students, 'student')}`}</span>
        </button>
      {/if}
    </div>
  {/snippet}
</Modal>
{#if batch}<WorkspaceDownloadDialog {batch} onClose={() => batch = null} onDownloaded={(kind, value) => saved[kind] = value} />{/if}

<style>
  form { display: flex; flex-direction: column; gap: .9rem; padding: 1.1rem; }
  p { margin: 0; }
  .running { color: var(--text-muted); font-size: .85rem; }
  progress { width: 100%; accent-color: var(--alert); }
  .actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: .6rem; }
  .actions button { display: inline-flex; align-items: center; justify-content: center; gap: .45rem; min-height: 40px; margin: 0; }
  @media (max-width: 520px) { .actions { flex-direction: column-reverse; } }
</style>
