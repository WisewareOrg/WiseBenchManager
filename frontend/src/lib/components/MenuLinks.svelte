<!-- @component The ways to the servers that Souschef reads, each in a tab of its own. A single one stands there by itself. -->
<script lang="ts">
  import type { Links } from '#lib/boundary';
  import Icon from './Icon.svelte';
  import MenuFold from './MenuFold.svelte';

  const { links }: { links: Links } = $props();
</script>

{#snippet sign()}<Icon name="links" />{/snippet}

{#if links.bakery === null}
  <div class="section">
    <a class="top" href={links.jenkins} target="_blank" rel="noopener external">
      {@render sign()}<span>Jenkins</span><Icon name="away" />
    </a>
  </div>
{:else}
  <MenuFold name="Links" {sign}>
    <a class="item" href={links.jenkins} target="_blank" rel="noopener external">
      <span class="cut">Jenkins</span><Icon name="away" />
    </a>
    <a class="item" href={links.bakery} target="_blank" rel="noopener external">
      <span class="cut">Bakery</span><Icon name="away" />
    </a>
  </MenuFold>
{/if}
