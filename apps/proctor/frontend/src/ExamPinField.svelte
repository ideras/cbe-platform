<script>
  // The exam PIN of an import, the same field for a question exam and a workspace exam: what the proctor types or has generated, with
  // a button that shows it. The class view keeps the PIN and whether it is shown, so both survive a preview of the exam.
  import Icon from '../../../../shared/theme/Icon.svelte';
  import { generatePin } from './pin.js';

  // source: what the exam is imported from ('file', 'package'), which never holds the PIN.
  let { pin = $bindable(''), showPin = $bindable(false), locked = false, source } = $props();
  const id = $props.id();
  // The PIN Generate made last: the note under the field stays while the field still holds it.
  let generated = $state('');
  function generate() { pin = generated = generatePin(); showPin = true; }
</script>

<div>
  <label class="field" for="{id}-pin">Exam PIN</label>
  <p class="hint" id="{id}-pin-hint">Students log in with it. It is not stored in the {source}.</p>
  <div class="input-wrap">
    <input id="{id}-pin" type={showPin ? 'text' : 'password'} bind:value={pin} required autocomplete="off" spellcheck="false" maxlength="256" aria-describedby="{id}-pin-hint" />
    <button type="button" class="icon-btn" onclick={() => showPin = !showPin} aria-label={showPin ? 'Hide PIN' : 'Show PIN'} aria-pressed={showPin} title={showPin ? 'Hide PIN' : 'Show PIN'}>
      <Icon name={showPin ? 'eyeOff' : 'eye'} size={18} />
    </button>
    <button type="button" class="generate" disabled={locked} onclick={generate} aria-label="Generate PIN" title="Generate a random 6-digit PIN"><Icon name="dice" size={16} />Generate</button>
  </div>
  <p class="generated" class:shown={generated && pin === generated} aria-live="polite">{generated && pin === generated ? 'A random PIN. You can see it again when you publish the exam.' : ''}</p>
</div>

<style>
  /* The mockups' PIN field: a monospace input as tall as the buttons beside it. */
  .field { display: block; font-weight: 700; }
  .hint { color: var(--text-muted); font-size: 12.5px; margin: 0 0 6px; }
  .input-wrap { display: flex; gap: 6px; }
  .input-wrap input { flex: 1; min-width: 0; min-height: 0; height: var(--control-h); padding: 0 10px; font: 15px var(--mono); letter-spacing: .08em; color: var(--text-main); border: 1px solid var(--control-border); border-radius: var(--radius-ctl); background: var(--bg-primary); }
  .input-wrap input:focus-visible { outline: 2px solid var(--transparent); outline-offset: 0; border-color: var(--action-primary); background: var(--paper); box-shadow: 0 0 0 3px var(--focus-halo); }
  button { min-height: 0; height: var(--control-h); margin: 0; padding: 0 18px; font-size: 14px; font-weight: 700; background: var(--bg-secondary); color: var(--text-main); border: 1px solid var(--border-subtle); border-radius: var(--radius-ctl); }
  button:hover:not(:disabled) { background: var(--selection-fill); border-color: var(--action-primary); color: var(--action-hover); }
  button:disabled { background: var(--bg-secondary); border-color: var(--border-subtle); color: var(--muted-dot); box-shadow: none; opacity: 1; cursor: not-allowed; }
  button:focus-visible { outline: 2px solid var(--action-primary); outline-offset: 2px; }
  .icon-btn { width: var(--control-h); flex: none; display: grid; place-items: center; padding: 0; }
  .generate { flex: none; display: inline-flex; align-items: center; gap: 6px; padding: 0 12px; font-weight: 600; font-size: 13px; }
  .generated { margin: 0; color: var(--text-muted); font-size: 12.5px; }
  .generated.shown { margin-top: 4px; }
</style>
