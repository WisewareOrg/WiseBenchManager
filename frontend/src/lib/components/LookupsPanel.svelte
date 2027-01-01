<!-- @component How much of what a build looked for it found in the build caches. -->
<script lang="ts">
  import type { Lookups } from '#lib/boundary';
  import { count, share } from '#lib/format';
  import Gauge from './Gauge.svelte';
  import Panel from './Panel.svelte';

  const { lookups }: { lookups: Lookups | null } = $props();
</script>

<Panel title="Found in the build caches" columns={4}>
  {#if !lookups}
    <p class="missing">Not recorded</p>
  {:else if lookups.wanted === 0}
    <p class="missing">It looked for no output.</p>
  {:else}
    <Gauge share={lookups.found / lookups.wanted} figure={share(lookups.found, lookups.wanted)} colour="amount">
      <div>{`${count(lookups.found)} of ${count(lookups.wanted)} outputs`}</div>
      <div>{`${count(lookups.wanted - lookups.found)} not found`}</div>
    </Gauge>
  {/if}
</Panel>
