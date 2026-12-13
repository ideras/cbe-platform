<script>
  import Icon from '../../../../shared/theme/Icon.svelte';
  // A list of consequences or checks, one colored row each: gone (destroyed), kept (stays, or ready), then (what follows) and
  // note (look at this). A row is [tone, icon, head, text]; head and text are each optional.
  let { rows, label = undefined } = $props();
</script>

<ul aria-label={label}>
  {#each rows as [tone, icon, head, text]}
    <li class={tone}><span class="mark"><Icon name={icon} size={13} /></span><div>{#if head}<strong>{head}</strong>{/if}{#if text}<span>{text}</span>{/if}</div></li>
  {/each}
</ul>

<style>
  ul { display: flex; flex-direction: column; gap: .45rem; margin: 0; padding: 0; list-style: none; }
  li { display: flex; align-items: flex-start; gap: .7rem; padding: .55rem .75rem; border-radius: 10px; font-size: .84rem; overflow-wrap: anywhere; }
  li div { min-width: 0; }
  strong { display: block; font-size: .9rem; }
  .mark { display: grid; place-items: center; flex: none; width: 24px; height: 24px; border-radius: 50%; }
  .gone { background: var(--alert-fill); color: var(--alert-text); }
  .gone .mark { background: var(--alert-strong); color: var(--paper); }
  .kept { background: var(--ok-fill); color: var(--ok-text); }
  .kept .mark { background: var(--ok-text); color: var(--ok-fill); }
  .then { background: var(--hover-fill); color: var(--text-main); }
  .then .mark { background: var(--action-hover); color: var(--hover-fill); }
  .note { background: var(--warn-fill); color: var(--warn-text); }
  .note .mark { background: var(--warn-text); color: var(--warn-fill); }
</style>
