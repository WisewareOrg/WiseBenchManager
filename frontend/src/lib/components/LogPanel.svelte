<!-- @component The way to the whole log of a run, for as long as Jenkins has it. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import { logOf } from '#lib/paths';
  import Panel from './Panel.svelte';

  const { run }: { run: Run } = $props();
</script>

<Panel title="Log of this run" columns={5}>
  <p class="row">
    {#if run.log === 'deleted'}
      Jenkins has deleted this log.
    {:else}
      <span class="second">Everything the run printed</span>
      <a class="button amount" href={logOf(run.job, run.run)} target="_blank" rel="noopener">Open the log</a>
    {/if}
  </p>
</Panel>
