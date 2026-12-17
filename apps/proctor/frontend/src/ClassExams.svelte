<script>
  import { formatTime } from '../../../../shared/exam/timing.js';
  import { onDestroy, tick } from 'svelte';
  import * as api from '$proctor-api';
  import ExamCard from './ExamCard.svelte';
  import CloseAdmissionDialog from './CloseAdmissionDialog.svelte';
  import PublishDialog from './PublishDialog.svelte';
  import ExamKindDialog from './ExamKindDialog.svelte';
  import ExamImport from './ExamImport.svelte';
  import WorkspaceImport from './WorkspaceImport.svelte';
  import ImageBuildDialog from './ImageBuildDialog.svelte';
  import DownloadDialog from './DownloadDialog.svelte';
  import ExamRemovals from './ExamRemovals.svelte';
  import GraderDialog from './GraderDialog.svelte';
  import PreviewDialog from './PreviewDialog.svelte';
  import { parseTime } from './dates.js';
  import { monitorExam } from './monitor.js';
  import Icon from '../../../../shared/theme/Icon.svelte';
  // The exams of one class, where the proctor prepares them: an exam is imported into a class and stays there, and publishing it
  // admits that class's students. Exam files are Markdown, compiled and checked in Go; this view shows the result and asks for
  // what the file leaves out: the PIN and whether students may go back to an exercise.
  let { view, entry: klass, disabled = false, onSelected, onRefresh } = $props();

  let source = $state(null);
  let choosingKind = $state(false);
  let importButton = $state();
  let importGeneration = 0;
  let examPreview = $state(null);
  // Only one of the two previews is open at a time.
  let workspacePreview = $state(null);
  let workspacePin = $state('');
  let workspaceShowPin = $state(false);
  // The exam whose own image is open in the image dialog.
  let imageExam = $state(null);
  // The exam whose grader is being replaced.
  let graderExam = $state(null);
  let showPin = $state(false);
  let pin = $state('');
  let forwardOnly = $state(false);
  let status = $state('');
  let problem = $state('');
  let working = $state(false);
  let modal = $state(null);
  let modalBusy = $state(false);
  let modalError = $state('');
  // The exam whose submissions are being downloaded, and the folder of the last download for the Open folder button.
  let downloadExam = $state(null);
  // What is being asked to be removed for good, { kind, exam } (see ExamRemovals), and what the Download submissions dialog
  // opened from the delete dialog last wrote, which that dialog repeats.
  let removal = $state(null);
  let deleteDownload = $state('');
  const deleteExam = $derived(removal?.kind === 'delete' ? removal.exam : null);
  let previewEntry = $state(null);
  let lastFolder = $state('');

  const exams = $derived((view.catalog?.exams ?? []).filter(exam => exam.class_id === klass.class_id));
  // Publishing replaces whatever is published, which may be an exam of another class.
  const current = $derived((view.catalog?.exams ?? []).find(exam => exam.published));
  // The students working in the exam an open dialog is about to replace or close, as the server reports them now. The dialog keeps the
  // exam it was opened for (the server refuses if another one has been published since); only the count follows the polling, so a
  // student who logs in while the dialog is open is seen before the proctor decides.
  const workingNow = $derived.by(() => {
    const seen = modal?.current;
    if (!seen) return 0;
    return (view.catalog?.exams ?? []).find(exam => exam.exam_id === seen.exam_id)?.active_sessions ?? seen.active_sessions ?? 0;
  });
  // The server has not answered yet and the last attempt failed (wrong token, server down): say why instead of "Loading…".
  const unreachable = $derived(!!view.error && !view.catalog_loaded);
  const locked = $derived(disabled || working || view.busy);

  function plural(n, noun) { return `${n} ${noun}${n === 1 ? '' : 's'}`; }
  function when(value) { return parseTime(value)?.toLocaleString() ?? null; }
  // What an exam's calculator is, for the import preview and the exam row; null when the exam has none. It
  // takes both wire shapes: the preview's summary (angle, disabled count) and the catalog's tools object
  // (angle_mode, disabled_functions) — the server applies the defaults in both. The angle is named only when
  // scientific mode is on, since only its trigonometric functions read it.
  function calculatorText(calculator) {
    // The object is sent only when the calculator is on, in both shapes; a missing object means no calculator.
    if (!calculator) return null;
    const modes = calculator.modes?.length ? calculator.modes : ['scientific'];
    const parts = [`Calculator: ${modes.join(', ')}`];
    if (modes.includes('scientific')) parts.push({ deg: 'degrees', rad: 'radians' }[calculator.angle ?? calculator.angle_mode] ?? 'selectable angle');
    const disabled = calculator.disabled ?? calculator.disabled_functions?.length ?? 0;
    if (disabled) parts.push(`${disabled} function${disabled === 1 ? '' : 's'} disabled`);
    return parts.join(' · ');
  }
  function span(entry) {
    const opens = when(entry.opens_at), closes = when(entry.closes_at);
    return opens || closes ? `${opens ?? 'any time'} → ${closes ?? 'no end'}` : 'any time';
  }
  // Whether new students could log in to this exam right now, by the server's clock.
  function admission(entry) {
    const now = new Date(view.catalog.server_time);
    if (entry.ends_at && now >= new Date(entry.ends_at)) return 'ended';
    if (entry.opens_at && now < new Date(entry.opens_at)) return 'not open yet';
    if (entry.closes_at && now >= new Date(entry.closes_at)) return 'closed';
    return 'open';
  }
  async function run(work) {
    working = true; problem = ''; status = ''; lastFolder = '';
    try { await work(); } catch (err) { problem = String(err); } finally { working = false; }
  }
  function discardSource() {
    importGeneration++;
    if (source) api.DiscardExamImport(source.classID, source.id).catch(() => {});
    source = null; choosingKind = false;
    examPreview = null; workspacePreview = null;
    showPin = false; pin = ''; forwardOnly = false;
    workspaceShowPin = false; workspacePin = '';
  }
  async function cancelKind() {
    discardSource();
    await tick();
    importButton?.focus();
  }
  function chooseSource() {
    if (locked || choosingKind) return;
    discardSource();
    const generation = importGeneration, classID = klass.class_id;
    return run(async () => {
      const selected = await api.ChooseExamSource(classID);
      if (selected.cancelled) return;
      if (generation !== importGeneration) {
        await api.DiscardExamImport(classID, selected.id).catch(() => {});
        return;
      }
      source = { ...selected, classID };
      choosingKind = true;
    });
  }
  function prepareImport(kind) {
    if (locked || !source || !choosingKind) return;
    const generation = importGeneration;
    return run(async () => {
      try {
        const result = await api.PrepareExamImport(source.classID, source.id, kind);
        if (generation !== importGeneration) return;
        choosingKind = false;
        examPreview = result.traditional ?? null;
        workspacePreview = result.workspace ?? null;
        forwardOnly = examPreview?.navigation === 'forward_only';
      } catch (err) {
        if (generation !== importGeneration) return;
        discardSource();
        throw err;
      }
    });
  }
  function storeExam() {
    const preview = examPreview ?? workspacePreview;
    if (locked || !source || !preview?.valid) return;
    const { classID, id } = source, className = klass.name;
    const workspace = !!workspacePreview;
    return run(async () => {
      try {
        if (workspace) await api.ImportWorkspaceExam(classID, id, workspacePin);
        else await api.ImportExam(classID, id, pin, forwardOnly);
        status = `Imported “${preview.title}” into ${className}. It is stored but not published: students cannot log in to it yet.${preview.own_image ? ' It has its own image: build it with the exam’s Image button before you publish.' : ''}`;
      } finally { discardSource(); await onRefresh(); }
    });
  }
  // Classes.svelte keys this view by class. Clean up the selection even if a picker or validation is still returning.
  onDestroy(discardSource);
  function contents(entry) {
    const parts = [plural(entry.exercise_count, 'exercise'), plural(entry.slot_count, 'answer field')];
    if (entry.points != null) parts.push(`${entry.points} points`);
    return parts.join(', ');
  }
  // Monitoring needs something to watch: the published exam, or one students have taken (closing admission does not end the
  // sessions already running).
  const monitorable = entry => entry.published || entry.total_sessions > 0;
  const monitor = exam => run(() => monitorExam(view, exam.exam_id, onSelected));

  // A workspace exam's download is its grade sheet (a CSV): the question exams' dialog downloads students' answers, which it has none of. The files of
  // a student are in the review window.
  function download(entry) {
    if (entry.kind !== 'workspace') { downloadExam = entry; return; }
    return run(async () => {
      const path = await api.SaveWorkspaceGrades(entry.exam_id);
      if (path) {
        status = `Grades of “${entry.title}” saved to ${path}. Grades that are not confirmed are in the advisory_points column, not in points.`;
        // Asked from the delete dialog, it is told there too, where the proctor is deciding whether what was kept is enough.
        if (deleteExam?.exam_id === entry.exam_id) deleteDownload = status;
      }
    });
  }

  // A download finished: show what was written and keep the folder for the Open folder button. Files that could not be
  // written are named so the proctor can retry just those.
  function downloaded(result) {
    const count = result.files.length;
    const noun = result.format === 'answers-only' ? 'answers-only submission' : 'submission';
    const skippedWorking = result.skipped.filter(item => item.status === 'working').length;
    const skippedFinishing = result.skipped.filter(item => item.status === 'finishing').length;
    if (result.failed.length) {
      const names = result.failed.map(item => item.student_name || item.account_number).filter(Boolean);
      status = `PARTIAL: downloaded ${count} of ${count + result.failed.length} ${noun}s to ${result.folder}. Retry for ${names.join(', ')}.`;
    } else {
      status = `Downloaded ${plural(count, noun)} to ${result.folder}.`;
      if (skippedWorking) status += ` ${plural(skippedWorking, 'student')} ${skippedWorking === 1 ? 'is' : 'are'} still working and ${skippedWorking === 1 ? 'was' : 'were'} skipped.`;
      if (skippedFinishing) status += ` ${plural(skippedFinishing, 'student')} ${skippedFinishing === 1 ? 'was' : 'were'} still finishing and ${skippedFinishing === 1 ? 'was' : 'were'} skipped.`;
    }
    if (result.warnings?.length) status += ' ' + result.warnings.join(' ');
    // Only a download that wrote students' files has a folder worth opening; the dashboard refuses to open any other.
    lastFolder = count > 0 ? result.folder : '';
    // A download made from the delete dialog is told there too, where the proctor is deciding whether the copies are enough.
    if (deleteExam?.exam_id === downloadExam?.exam_id) deleteDownload = status;
  }
  async function openFolder() {
    problem = '';
    try { await api.OpenDownloadFolder(); } catch (err) { problem = String(err); }
  }
  // A purge finished: the status line, which stays after the dialog closes, says what was deleted and, if some images could not
  // be, which to retry. The exam list is read again to show the exam as it is now.
  async function purged(result) {
    lastFolder = '';
    status = `Screenshots of “${removal.exam.title}”: ${result.deleted} deleted. ${result.complete ? 'Complete; this exam accepts no more images.' : `PARTIAL: retry for image IDs ${result.failed_screenshot_ids.join(', ')}.`} Delete downloaded copies, exports and backups separately.`;
    await onRefresh().catch(() => {});
  }
  // A deletion finished: the status line, which stays after the dialog closes, says what went and what did not. The exam list is
  // read again, so the exam is gone from it.
  async function deleted(result) {
    lastFolder = '';
    if (result.sessions > 0) {
      status = `Exam “${result.title}” deleted with its ${plural(result.sessions, 'submission')} and ${plural(result.screenshots, 'screenshot')}. Copies you downloaded, exports and backups are not touched.`;
      if (result.files_pending) status += ` ${plural(result.files_pending, 'screenshot file')} could not be removed from the server yet; it keeps trying.`;
    } else status = `Exam “${result.title}” deleted.`;
    await onRefresh().catch(() => {});
  }
  // Student work was erased: the status line says so after the dialog closes, and the card is read again.
  async function erased(result) {
    lastFolder = '';
    status = `Student work of “${removal.exam.title}” erased for ${plural(result.students, 'student')}. The grades are still here.`;
    await onRefresh().catch(() => {});
  }
  // An exam has a new grader: the status line, which stays after the dialog closes, says what is left to do.
  function graderReplaced(result) {
    lastFolder = '';
    status = `The grader of “${graderExam.title}” was replaced.${result.graded ? ' Grade the class again in the monitoring window and confirm the new grades.' : ''}`;
  }
  function ask(kind, exam = null) {
    modalError = '';
    modal = { kind, entry: exam, klass, current, currentClass: view.catalog?.current_class_name ?? '', serverTime: view.catalog?.server_time, admission: exam ? admission(exam) : 'open' };
  }
  // A publish went through. The dialog stays open with the PIN and the way to the live roster; the status line, which stays after it
  // closes, says what is published, and the exam list is read again to show the exam as it is now.
  async function published() {
    lastFolder = '';
    const { entry } = modal;
    status = `“${entry.title}” is published to ${klass.name}. Its students log in with the exam PIN. Use Monitor to watch them in the monitoring window.`;
    try { await onSelected(); } catch {}
  }
  // allowActive is the proctor's override: closing admission while students are still working in the exam needs it.
  async function confirm({ allowActive = false } = {}) {
    if (modalBusy) return;
    modalBusy = true; modalError = ''; lastFolder = '';
    const { current } = modal;
    try {
      await api.Unpublish(current.exam_id, allowActive, true);
      status = `Admission is closed. Students already in “${current.title}” keep working; nobody else can log in.`;
      modal = null;
      await onRefresh();
    } catch (err) { modalError = String(err); await onRefresh().catch(() => {}); }
    finally { modalBusy = false; }
  }
</script>

<div class="exams">
<section class="panel" aria-label="Exams">
  <header class="panel-head"><h2>Exams</h2><span class="sub">Newest first</span><div class="tools"><button class:primary={!examPreview?.valid && !workspacePreview?.valid} disabled={locked} bind:this={importButton} onclick={chooseSource}><Icon name="download" size={16} />Import exam…</button></div></header>
  <div class="panel-body">
  {#if unreachable}
    <p class="wide" role="alert">Cannot load the exams from the server. {view.error}</p>
  {:else if !view.catalog_loaded}<p class="muted">Loading exams…</p>{/if}
  <div class="info"><Icon name="info" size={15} /><span>Monitoring an exam does not let students in; only publishing does.</span></div>
  {#if status}<p role="status">{status}{#if lastFolder} <button type="button" class="open-folder" disabled={working} onclick={openFolder}>Open folder</button>{/if}</p>{/if}
  {#if problem}<p role="alert">{problem}</p>{/if}

  {#if examPreview}
    <ExamImport preview={examPreview} className={klass.name}
      contents={contents(examPreview)} duration={formatTime(examPreview.duration_seconds)} grace={formatTime(examPreview.grace_seconds)}
      calculator={calculatorText(examPreview.calculator)} logins={span(examPreview)}
      bind:pin bind:showPin bind:forwardOnly {locked} {working}
      onImport={storeExam} onCancel={discardSource} onChoose={chooseSource} />
  {/if}

  {#if workspacePreview}
    <WorkspaceImport preview={workspacePreview} className={klass.name} bind:pin={workspacePin} bind:showPin={workspaceShowPin} {locked} {working}
      onImport={storeExam} onCancel={discardSource} onChoose={chooseSource} />
  {/if}

  {#if view.catalog_loaded}
    {#if exams.length === 0}
      <p>This class has no exams yet. Import one from its Markdown file.</p>
    {:else}
      <div class="exam-list">{#each exams as entry (entry.exam_id)}
        <ExamCard {entry} monitored={entry.exam_id === view.exam_id} {locked} deemphasized={!!examPreview?.valid}
          monitorable={monitorable(entry)} calculator={calculatorText(entry.tools?.calculator)} logins={span(entry)} admission={admission(entry)}
          onMonitor={monitor} onPreview={entry => previewEntry = entry} onPublish={entry => ask('publish', entry)} onUnpublish={entry => ask('unpublish', entry)}
          onImage={entry => imageExam = entry} onGrader={entry => graderExam = entry} onDownload={download} onPurge={entry => removal = { kind: 'purge', exam: entry }} onDelete={entry => { deleteDownload = ''; removal = { kind: 'delete', exam: entry }; }} onErase={entry => removal = { kind: 'erase', exam: entry }} />
      {/each}</div>
    {/if}
  {/if}
  </div>
</section>
</div>
{#if choosingKind}
  <ExamKindDialog file={source.file} detected={source.kind} {locked} {working} onCancel={cancelKind} onValidate={prepareImport} />
{/if}
{#if modal?.kind === 'publish'}<PublishDialog details={modal} working={workingNow} onClose={() => modal = null} onPublished={published} onFailed={() => onRefresh().catch(() => {})} onMonitor={() => monitorExam(view, modal.entry.exam_id, onSelected)} />
{:else if modal}<CloseAdmissionDialog details={modal} working={workingNow} busy={modalBusy} error={modalError} onCancel={() => modal = null} onConfirm={confirm} />{/if}
{#if downloadExam}<DownloadDialog exam={downloadExam} onClose={() => downloadExam = null} onDownloaded={downloaded} />{/if}
<ExamRemovals bind:removal exams={view.catalog?.exams ?? []} className={klass.name} server={view.server} downloadNote={deleteDownload} onDownload={download}
  onPurged={purged} onDeleted={deleted} onErased={erased} onChanged={() => onRefresh().catch(() => {})} />
{#if imageExam}<ImageBuildDialog entry={imageExam} {locked} onClose={() => imageExam = null} onChanged={() => onRefresh().catch(() => {})} />{/if}
{#if graderExam}<GraderDialog exam={graderExam} className={klass.name} onClose={() => graderExam = null} onReplaced={graderReplaced} onMonitor={monitor} />{/if}
{#if previewEntry}<PreviewDialog entry={previewEntry} onClose={() => previewEntry = null} />{/if}

<style>
  .exams { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--space-4); min-width: 0; align-content: start; overflow-wrap: anywhere; }
  .wide { white-space: pre-line; }
  .panel { min-width: 0; overflow: hidden; background: var(--bg-raised); border: 1px solid var(--border-subtle); border-radius: 14px; box-shadow: var(--shadow-card); }
  .panel-head { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem; padding: .8rem 1rem; background: var(--header-soft); border-bottom: 1px solid var(--cyan-border); }
  h2 { margin: 0; color: var(--action-hover); font-size: 1.05rem; }
  .sub { color: var(--text-muted); font-size: .82rem; }
  .tools { display: flex; flex-wrap: wrap; gap: .5rem; margin-left: auto; }
  .tools button { display: inline-flex; align-items: center; gap: .45rem; min-height: 38px; margin: 0; padding: .3rem 1rem; border-radius: 9px; font-size: .92rem; }
  .panel-body { display: flex; flex-direction: column; gap: .9rem; padding: 1rem; min-width: 0; }
  .panel-body > p { margin: 0; }
  .info { display: flex; align-items: flex-start; gap: .5rem; padding: .5rem .7rem; border: 1px dashed var(--border-subtle); border-radius: 9px; background: var(--bg-primary); color: var(--text-muted); font-size: .85rem; }
  .info :global(svg) { color: var(--action-primary); margin-top: .12rem; }
  .exam-list { display: grid; grid-template-columns: minmax(0, 1fr); gap: .9rem; }
  .open-folder { margin: 0 0 0 var(--space-2); padding: .15rem .6rem; font-size: var(--text-sm); }
</style>
