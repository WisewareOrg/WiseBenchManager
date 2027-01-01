<!-- @component A titled panel, which folds to its header. -->
<script lang="ts">
  import { type Snippet, untrack } from 'svelte';
  import Icon from './Icon.svelte';

  interface Props {
    /** The whole title, also as its tooltip. */
    title: string;
    /** The title as it is drawn, when that is not plain text. */
    heading?: Snippet;
    /** How many of the page's twelve columns it takes where there is room for panels side by side. */
    columns?: number;
    /** What the header says on its right. */
    figure?: Snippet;
    /** Whether there is nothing to show but the header. */
    bare?: boolean;
    /** Whether it is folded at first. */
    folded?: boolean;
    children?: Snippet;
  }
  const { title, heading, columns = 12, figure, bare = false, folded = false, children }: Props = $props();
  let shut = $state(untrack(() => folded));
</script>

{#snippet name()}
  <h2 {title}>
    {#if heading}{@render heading()}{:else}{title}{/if}
  </h2>
{/snippet}

<section class="panel" aria-label={title} style:--columns={columns}>
  <header>
    {#if !bare}
      <button class="fold" aria-expanded={!shut} onclick={() => (shut = !shut)}>
        <Icon name="open" />
        {@render name()}
      </button>
    {:else}
      {@render name()}
    {/if}
    {#if figure}
      <div class="figure">{@render figure()}</div>
    {/if}
  </header>
  {#if children && !bare && !shut}
    <div class="body">{@render children()}</div>
  {/if}
</section>
