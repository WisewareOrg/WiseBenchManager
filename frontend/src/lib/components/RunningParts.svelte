<!-- @component A panel for each build and each test run of a run that is running. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import { isBuild, lanes } from '#lib/names';
  import ResultsPanel from './ResultsPanel.svelte';
  import StepsPanel from './StepsPanel.svelte';

  const { run, now }: { run: Run; now: number } = $props();
  const running = $derived(
    lanes(run)
      .flatMap(({ parts }) => parts)
      .filter(({ part }) => part.state === 'running'),
  );
</script>

{#each running as of (of.part.part)}
  {#if isBuild(of.part)}
    <StepsPanel {run} {of} build={of.part} {now} />
  {:else}
    <ResultsPanel {run} {of} tests={of.part} {now} columns={running.length === 1 ? 12 : 6} />
  {/if}
{/each}
