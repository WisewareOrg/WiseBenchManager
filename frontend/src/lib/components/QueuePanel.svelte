<!-- @component The runs that Jenkins has not started, each with Jenkins' own words for why. -->
<script lang="ts">
  import type { Queued } from '#lib/boundary';
  import { clock } from '#lib/format';
  import { jobName, wholeJobName } from '#lib/names';
  import Panel from './Panel.svelte';

  const { queued }: { queued: Queued[] } = $props();
</script>

<Panel title="In the queue">
  <ul class="list" aria-label="In the queue">
    {#each queued as { job, why, since }, i (i)}
      <li class="row">
        <span title={wholeJobName(job)}>{jobName(job)}</span>
        <span class="minor">{why}</span>
        <span class="amount">{`since ${clock(since)}`}</span>
      </li>
    {/each}
  </ul>
</Panel>
