<!-- @component The name of a measured value with the requirements behind its limits and the test that measured it with its
file, since values of several tests can have the same name. -->
<script lang="ts">
  import type { Limit, Margin } from '#lib/boundary';
  import ResultLabel from './ResultLabel.svelte';

  const { margin, name, limits }: { margin: Margin; name: string; limits: Limit[] } = $props();
  const requirements = $derived([...new Set(limits.map(({ requirement }) => requirement))]);
</script>

<span class="value-name">
  <span>{name}</span>
  {#each requirements as requirement (requirement)}
    {#if requirement}
      <span class="tag">{requirement}</span>
    {:else}
      <span class="minor">requirement not recorded</span>
    {/if}
  {/each}
  <span class="second"><ResultLabel result={margin} beside={requirements} file={margin.file} /></span>
</span>
