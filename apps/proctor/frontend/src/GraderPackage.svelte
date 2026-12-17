<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { counted } from './erase.js';
  // The package chosen to replace an exam's grader with: what it is, and what the exam's gradings are or why its grader cannot be used.
  let { exam, choice } = $props();
  const otherTitle = $derived(!!choice.title && choice.title !== exam.title);
</script>

<div class="subject">
  <span class="tile"><Icon name="folder" size={18} /></span>
  <div><strong>{choice.title || choice.folder}</strong><small>{choice.folder}/grading{choice.files ? ` · ${counted(choice.files, 'file')}` : ''}</small></div>
</div>

{#if choice.problems.length}
  <div role="alert" class="refused">
    <strong>This package cannot grade the exam.</strong>
    <ul>{#each choice.problems as item}<li>{item}</li>{/each}</ul>
  </div>
{:else if choice.same}
  <p class="notice" role="status"><Icon name="info" size={16} /><span><strong>The exam already has this grader.</strong> Nothing in the package’s grading folder changed. Save your correction and choose the package again.</span></p>
{:else}
  {#if otherTitle}<p class="notice warn"><Icon name="warning" size={16} /><span>The package’s title is <strong>{choice.title}</strong> and this exam’s is <strong>{exam.title}</strong>. Check that it is the right package.</span></p>{/if}
  {#if choice.running}<p class="notice warn"><Icon name="clock" size={16} /><span><strong>{counted(choice.running, 'grading')} {choice.running === 1 ? 'is' : 'are'} waiting or running.</strong> The server replaces the grader only when none is.</span></p>{/if}
  <dl aria-label="Grades of the exam">
    <div><dt>{choice.graded === 1 ? 'student graded' : 'students graded'} so far</dt><dd>{choice.graded.toLocaleString()}</dd></div>
    <div><dt>{choice.confirmed === 1 ? 'grade' : 'grades'} confirmed</dt><dd>{choice.confirmed.toLocaleString()}</dd></div>
  </dl>
{/if}

<style>
  .subject { display: flex; align-items: center; gap: .7rem; padding: .6rem .75rem; border: 1px solid var(--border-subtle); border-radius: 10px; background: var(--bg-primary); }
  .subject div { min-width: 0; overflow-wrap: anywhere; }
  .tile { display: grid; place-items: center; flex: none; width: 34px; height: 34px; border-radius: 9px; background: var(--selection-fill); color: var(--action-primary); }
  small { display: block; color: var(--text-muted); font-family: var(--font-mono); font-size: .78rem; }
  .refused { margin: 0; padding: .65rem .8rem; border-left: 4px solid var(--alert); border-radius: 9px; background: var(--alert-fill); color: var(--alert-text); font-size: .88rem; overflow-wrap: anywhere; }
  ul { margin: .35rem 0 0; padding-left: 1.1rem; }
  .notice { display: flex; align-items: flex-start; gap: .55rem; margin: 0; padding: .55rem .7rem; border-left: 4px solid var(--action-primary); border-radius: 9px; background: var(--hover-fill); color: var(--text-main); font-size: .88rem; overflow-wrap: anywhere; }
  .notice.warn { border-left-color: var(--warn); background: var(--warn-fill); color: var(--warn-text); }
  .notice :global(svg) { flex: none; margin-top: .1rem; }
  .notice span { min-width: 0; }
  dl { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .5rem; margin: 0; }
  dl div { display: flex; flex-direction: column-reverse; justify-content: flex-end; padding: .4rem .6rem; border: 1px solid var(--border-subtle); border-top: 3px solid var(--accent-cyan); border-radius: 10px; background: var(--bg-primary); }
  dl div:last-child { border-top-color: var(--ok); }
  dd { margin: 0; font-family: var(--font-mono); font-size: 1.25rem; font-weight: 700; }
  dt { color: var(--text-muted); font-size: .78rem; }
  @media (max-width: 480px) { dl { grid-template-columns: minmax(0, 1fr); } }
</style>
