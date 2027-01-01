<!-- @component A section of the menu that opens to what is below it: at a press, and in the folded menu also while the
pointer is there. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { getFrame } from '#lib/frame.svelte';
  import Icon from './Icon.svelte';

  interface Props {
    name: string;
    /** Whether the open page is one of its own. */
    here?: boolean;
    sign: Snippet;
    /** What is below it. */
    children: Snippet;
  }
  const { name, here = false, sign, children }: Props = $props();
  const frame = getFrame();
  const open = $derived(frame.open === name);

  function press(): void {
    frame.open = open && !frame.peek ? '' : name;
    frame.peek = false;
  }
</script>

<div
  class={['section', { here, open }]}
  role="group"
  aria-label={name}
  onpointerenter={() => {
    if (!frame.folded || frame.open) return;
    frame.open = name;
    frame.peek = true;
  }}
  onpointerleave={() => {
    if (frame.peek) frame.open = '';
  }}
>
  <button class="top" aria-expanded={open} aria-controls={`below-${name}`} onclick={press}>
    {@render sign()}<span>{name}</span><Icon name="open" />
  </button>
  <div class="below" id={`below-${name}`}>
    <div>{@render children()}</div>
  </div>
</div>
