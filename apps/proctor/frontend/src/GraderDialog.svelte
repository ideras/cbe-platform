<script>
  import { onDestroy, onMount, tick } from 'svelte';
  import * as api from '$proctor-api';
  import Modal from './Modal.svelte';
  import ImpactRows from './ImpactRows.svelte';
  import GraderPackage from './GraderPackage.svelte';
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { counted } from './erase.js';
  // Replacing the grader of a workspace exam that is already in its class: the proctor chooses the corrected package, the server says
  // whether its grading folder fits the exam, and after a tick the exam has it. The grades there are stay until each one is made again.
  let { exam, className = '', onClose, onReplaced, onMonitor } = $props();

  // The package chosen (see dashboard.GraderChoice), and what replacing the grader did.
  let choice = $state.raw(null);
  let result = $state.raw(null);
  let working = $state('');
  let confirmed = $state(false);
  let problem = $state('');
  let main = $state(null);
  let closed = false;

  const fits = $derived(!!choice?.id);
  const ready = $derived(fits && confirmed && !working);
  const plan = $derived([
    ['kept', 'check', 'Kept', 'The students’ work, the TODO items and their points, and every grade there is, confirmed or not.'],
    ['note', 'warning', 'Not taken from the package', 'Its instructions, starter project and image. Only the grading folder and grade_timeout are used.'],
    ['then', 'info', 'Afterwards', 'Grade the class again and confirm the new grades: no grade changes by itself.'],
  ]);
  const after = $derived(result && [
    ['kept', 'check', 'The next gradings use it', 'The students’ work and the grades there are were not touched.'],
    result.graded
      ? ['then', 'info', 'Now grade the class again', `${counted(result.graded, 'student')} ${result.graded === 1 ? 'has a grade' : 'have grades'} from the earlier grader${result.confirmed ? `, ${result.confirmed.toLocaleString()} of them confirmed` : ''}. Grade submissions is in the monitoring window.`]
      : ['then', 'info', 'Nobody has been graded yet', 'Grade submissions is in the monitoring window.'],
    result.confirmed && ['note', 'warning', 'Confirm the new grades', 'A confirmed grade stands, in the reports too, until you confirm the new one.'],
  ].filter(Boolean));

  async function settle() {
    working = '';
    await tick();
    main?.focus();
  }
  onMount(() => main?.focus());
  onDestroy(() => { closed = true; forget(); });
  function forget() {
    if (choice?.id) api.DiscardGrader(choice.id).catch(() => {});
  }

  async function choose() {
    if (working) return;
    working = 'choosing'; problem = '';
    try {
      const next = await api.ChooseGrader(exam.exam_id);
      if (closed) { if (next.id) api.DiscardGrader(next.id).catch(() => {}); return; }
      if (!next.cancelled) { choice = next; confirmed = false; }
    } catch (err) { choice = null; problem = String(err); }
    await settle();
  }
  // The exam is the caller's, and closing takes it away.
  function monitor() {
    const graded = exam;
    onClose();
    onMonitor(graded);
  }
  async function replace() {
    if (!ready) return;
    working = 'replacing'; problem = '';
    try {
      result = await api.ReplaceGrader(exam.exam_id, choice.id, true);
      choice = null;
      onReplaced?.(result);
    } catch (err) { problem = String(err); confirmed = false; }
    await settle();
  }
</script>

<Modal title="Replace grader" titleId="grader-title" subtitle={`${exam.title} · ${className}`} tone="deep" icon="fileCheck" width="36rem" compact lightDismiss busy={!!working} {onClose}>
  <form id="replace-grader" onsubmit={event => { event.preventDefault(); replace(); }}>
    {#if result}
      <p class="done" role="status"><Icon name="done" size={20} /><strong>Grader replaced.</strong></p>
      <ImpactRows rows={after} label="What to do now" />
    {:else}
      {#if choice}<GraderPackage {exam} {choice} />
      {:else}<p class="lead">Choose the <code>workspace.md</code> of the corrected package. The exam then grades with that package’s <code>grading</code> folder.</p>{/if}
      {#if !choice || fits}<ImpactRows rows={plan} label="What replacing the grader does" />{/if}
      {#if fits}
        <label class="confirm" class:checked={confirmed}>
          <input type="checkbox" bind:checked={confirmed} disabled={!!working} />
          <span>I confirm that <strong>{exam.title}</strong> is graded with <code>{choice.folder}/grading</code> from now on.</span>
        </label>
      {/if}
      {#if working === 'choosing'}<p role="status" class="hint">Waiting for the package…</p>{/if}
      {#if working === 'replacing'}<p role="status" class="hint">Sending the grading folder to the server…</p><progress aria-label="Replacing the grader"></progress>{/if}
    {/if}
    {#if problem}<p role="alert">{problem}</p>{/if}
  </form>
  {#snippet footer()}
    <div class="actions">
      {#if result}
        <button type="button" onclick={onClose}>Close</button>
        <button type="button" class="primary" bind:this={main} onclick={monitor}><Icon name="monitor" size={16} />Open monitoring</button>
      {:else if fits}
        <button type="button" class="other" disabled={!!working} onclick={choose}>Choose another…</button>
        <button type="button" disabled={!!working} onclick={onClose}>Cancel</button>
        <button type="submit" form="replace-grader" class="primary" disabled={!ready}>{working === 'replacing' ? 'Replacing…' : choice.has_grader ? 'Replace grader' : 'Add grader'}</button>
      {:else}
        <button type="button" disabled={!!working} onclick={onClose}>Cancel</button>
        <button type="button" class="primary" bind:this={main} disabled={!!working} onclick={choose}><Icon name="folder" size={16} />{choice ? 'Choose again…' : 'Choose package…'}</button>
      {/if}
    </div>
  {/snippet}
</Modal>

<style>
  form { display: flex; flex-direction: column; gap: .9rem; padding: 1.1rem; }
  p { margin: 0; overflow-wrap: anywhere; }
  .lead { font-size: .92rem; }
  .hint { color: var(--text-muted); font-size: .85rem; }
  code { font-family: var(--font-mono); font-size: .88em; }
  .confirm { display: flex; align-items: flex-start; gap: .6rem; padding: .65rem .8rem; border: 1px solid var(--border-subtle); border-left: 4px solid var(--warn); border-radius: 9px; background: var(--bg-primary); font-size: .9rem; cursor: pointer; overflow-wrap: anywhere; }
  .confirm.checked { border-left-color: var(--ok); background: var(--ok-fill); color: var(--ok-text); }
  .confirm input { flex: none; width: 18px; height: 18px; margin: .1rem 0 0; accent-color: var(--ok-text); }
  .confirm span { min-width: 0; }
  .done { display: flex; align-items: center; gap: .6rem; padding: .7rem .8rem; border-left: 5px solid var(--ok); border-radius: 9px; background: var(--ok-fill); color: var(--ok-text); }
  progress { width: 100%; accent-color: var(--action-primary); }
  .actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: .6rem; width: 100%; }
  .actions button { display: inline-flex; align-items: center; justify-content: center; gap: .45rem; min-height: 40px; margin: 0; }
  .actions .other { margin-right: auto; }
  @media (max-width: 480px) { .actions { flex-direction: column-reverse; } .actions .other { margin-right: 0; } }
</style>
