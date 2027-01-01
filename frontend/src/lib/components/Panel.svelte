<!-- @component A titled panel. It folds to its header, and one with a second depth grows to the full width to show
all. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { View } from '#lib/view.svelte';

  interface Props {
    /** The whole title, also as its tooltip. */
    title: string;
    /** The title as it is drawn, when that is not plain text. */
    heading?: Snippet;
    /** How many of the page's twelve columns it takes where there is room for panels side by side. */
    columns?: number;
    /** What the header says on its right. */
    figure?: Snippet;
    /** Whether there is more to show than the first depth does. */
    deep?: boolean;
    /** Whether there is nothing to show but the header. */
    bare?: boolean;
    view?: View;
    children?: Snippet;
  }
  const {
    title,
    heading,
    columns = 12,
    figure,
    deep = false,
    bare = false,
    view = new View(),
    children,
  }: Props = $props();
</script>

{#snippet name()}
  <h2 {title}>
    {#if heading}{@render heading()}{:else}{title}{/if}
  </h2>
{/snippet}

<section class="panel" aria-label={title} style:--columns={view.all ? 12 : columns}>
  <header>
    {#if !bare}
      <button class="fold" aria-expanded={!view.folded} onclick={() => (view.folded = !view.folded)}>
        <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 5.5l5 5 5-5" /></svg>
        {@render name()}
      </button>
    {:else}
      {@render name()}
    {/if}
    {#if figure}
      <div class="figure">{@render figure()}</div>
    {/if}
    {#if deep}
      <button class="depth" aria-label={view.all ? 'Less' : 'More'} onclick={() => (view.all = !view.all)}>
        <svg class="icon" viewBox="0 0 16 16" aria-hidden="true">
          <path d="M9.5 2H14v4.5M14 2L9 7M6.5 14H2V9.5M2 14l5-5" />
        </svg>
      </button>
    {/if}
  </header>
  {#if children && !bare && !view.folded}
    <div class="body">{@render children()}</div>
  {/if}
</section>
