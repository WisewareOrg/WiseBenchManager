<!-- @component The name of a measured value with the requirements behind its limits and the test that measured it, since
values of several tests can have the same name. -->
<script lang="ts">
  import type { Limit } from '#lib/boundary';
  import ResultLabel from './ResultLabel.svelte';

  const { name, limits, test }: { name: string; limits: Limit[]; test: string } = $props();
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
  <span class="second"><ResultLabel result={{ test, name: test }} beside={requirements} /></span>
</span>
