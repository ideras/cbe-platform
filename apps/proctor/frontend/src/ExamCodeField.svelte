<script module>
  // Whether what was typed is the exam's code. Case does not count: the code is part of the exam's ID, in hexadecimal.
  export const codeMatches = (typed, code) => typed.toLowerCase() === code.toLowerCase();
</script>

<script>
  // The exam's code (the first eight characters of its ID), typed by hand to unlock an irreversible act. Pasting is refused, so it is
  // read and typed, and the field takes no more characters than the code has. The mark beside it turns on when the code matches.
  // There is no wrapper: the label and the row are laid out by the dialog around them.
  import Icon from '../../../../shared/theme/Icon.svelte';

  let { code, id, value = $bindable(''), disabled = false } = $props();
  let input = $state(null);
  const matches = $derived(codeMatches(value, code));

  export function focus() { input?.focus(); }
</script>

<label class="type-label" for={id}>Type the exam code <code>{code}</code> to unlock</label>
<div class="type-row">
  <input {id} class="code-input" class:match={matches} bind:this={input} bind:value type="text" autocomplete="off" spellcheck="false"
    placeholder={code} maxlength={code.length} {disabled} onpaste={event => event.preventDefault()} />
  <span class="state" class:on={matches} aria-hidden="true"><Icon name="check" size={13} /></span>
</div>

<style>
  .type-label { display: block; margin-bottom: .35rem; color: var(--text-muted); font-size: .85rem; }
  .type-label code { padding: .05rem .3rem; border-radius: 4px; background: var(--alert-fill); color: var(--alert-text); font-weight: 700; }
  .type-row { display: flex; align-items: center; gap: .5rem; }
  .type-row .code-input { flex: 1; min-width: 0; height: 40px; padding: 0 .75rem; border-radius: 9px; background: var(--bg-raised); font-family: var(--font-mono); font-size: .95rem; font-weight: 700; letter-spacing: .05em; }
  .type-row .code-input:focus-visible { border-color: var(--alert); background: var(--bg-raised); box-shadow: 0 0 0 3px var(--alert-halo); }
  .type-row .code-input.match, .type-row .code-input.match:focus-visible { border-color: var(--alert); background: var(--alert-fill); color: var(--alert-text); }
  .type-row .code-input:disabled { background: var(--bg-secondary); }
  .code-input:disabled::placeholder { color: var(--muted-dot); }
  .state { display: grid; place-items: center; flex: none; width: 24px; height: 24px; border-radius: 50%; color: var(--transparent); }
  .state.on { background: var(--alert-strong); color: var(--paper); }
</style>
