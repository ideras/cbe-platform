<script>
  import ImpactRows from './ImpactRows.svelte';
  import { counted } from './erase.js';
  import { sizeText } from './workspace.js';
  // What erasing a workspace exam's student work destroys, keeps and leaves impossible, and the grades that are not safe yet.
  let { preview } = $props();
  const tiles = $derived([
    [preview.files.toLocaleString(), 'submitted files'],
    [preview.snapshots.toLocaleString(), 'saved snapshots'],
    [preview.recordings.toLocaleString(), 'terminal recordings'],
    [sizeText(preview.bytes), 'freed on the server'],
  ]);
  const rows = $derived([
    ['gone', 'close', 'Erased forever', `The files of ${counted(preview.students, 'student')}, their saved history, their terminal recordings, and any workspace still on the server.`],
    ['kept', 'check', 'Kept', 'Grades and test results, the event log, screenshots, the exam and your copies on this computer.'],
    ['then', 'info', 'Afterwards', 'No student of this exam can be graded again, and their files and reports cannot be downloaded.'],
  ]);
  const unsafe = $derived([
    preview.ungraded && ['note', 'warning', `${counted(preview.ungraded, 'student')} ${preview.ungraded === 1 ? 'has' : 'have'} no grade.`, 'They cannot be graded after this.'],
    preview.unconfirmed && ['note', 'warning', `${counted(preview.unconfirmed, 'grade')} ${preview.unconfirmed === 1 ? 'is' : 'are'} not confirmed.`, 'Check them first: you will not see the code again.'],
  ].filter(Boolean));
</script>

<dl aria-label="What would be erased">
  {#each tiles as [value, label]}<div><dt>{label}</dt><dd>{value}</dd></div>{/each}
</dl>
<ImpactRows {rows} label="What erasing does" />
{#if unsafe.length}<ImpactRows rows={unsafe} label="Grades to look at first" />{/if}

<style>
  dl { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: .5rem; margin: 0; }
  dl div { display: flex; flex-direction: column-reverse; justify-content: flex-end; min-width: 0; padding: .4rem .55rem; border: 1px solid var(--alert-border); border-top: 4px solid var(--alert); border-radius: 10px; background: var(--alert-fill); color: var(--alert-text); }
  dd { margin: 0; font-family: var(--font-mono); font-size: 1.15rem; font-weight: 700; overflow-wrap: anywhere; }
  dt { font-size: .74rem; }
  @media (max-width: 520px) { dl { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
