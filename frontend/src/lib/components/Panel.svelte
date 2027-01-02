<!-- @component A titled panel, which folds to its header and, where it has more to show, opens to the whole width. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  interface Props {
    /** The whole title, also as its tooltip. */
    title: string;
    /** The title as it is drawn, when that is not plain text. */
    heading?: Snippet;
    /** How many of the page's twelve columns it takes where there is room for panels side by side. */
    columns?: number;
    /** What the header says on its right. */
    figure?: Snippet | undefined;
    /** What chooses or finds in the panel; hidden while it is folded. */
    controls?: Snippet | undefined;
    /** Whether there is nothing to show but the header. */
    bare?: boolean;
    /** Whether it shows all it has, over the whole width. */
    deep?: boolean;
    /** Asks for all of it, or for less again; given where there is more than it shows at first. */
    ondeep?: (() => void) | undefined;
    /** Whether it is folded at first, and again whenever this changes. */
    folded?: boolean;
    /** Hears of it when a press folds or unfolds the panel. */
    onfold?: (folded: boolean) => void;
    children?: Snippet;
  }
  const {
    title,
    heading,
    columns = 12,
    figure,
    controls,
    bare = false,
    deep = false,
    ondeep,
    folded = false,
    onfold,
    children,
  }: Props = $props();
  let shut = $derived(folded);

  function fold(): void {
    shut = !shut;
    onfold?.(shut);
  }
</script>

{#snippet name()}
  <h2 {title}>
    {#if heading}{@render heading()}{:else}{title}{/if}
  </h2>
{/snippet}

<section class="panel" aria-label={title} style:--columns={deep ? 12 : columns}>
  <header>
    {#if !bare}
      <button class="fold" aria-expanded={!shut} onclick={fold}>
        <Icon name="open" />
        {@render name()}
      </button>
    {:else}
      {@render name()}
    {/if}
    {#if figure}
      <div class="figure">{@render figure()}</div>
    {/if}
    {#if !shut && (ondeep !== undefined || controls !== undefined)}
      <div class="controls">
        {@render controls?.()}
        {#if ondeep}
          <button class="button" onclick={ondeep}>{deep ? 'Less' : 'More'}</button>
        {/if}
      </div>
    {/if}
  </header>
  {#if children && !bare && !shut}
    <div class="body">{@render children()}</div>
  {/if}
</section>
