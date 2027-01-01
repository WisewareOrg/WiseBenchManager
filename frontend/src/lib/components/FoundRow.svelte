<!-- @component A past build with what it found in the build caches of all it looked for. -->
<script lang="ts">
  import type { BuildRow } from '#lib/boundary';
  import { count, moment, share } from '#lib/format';
  import { runPage } from '#lib/paths';
  import PastRun from './PastRun.svelte';

  interface Props {
    row: BuildRow;
    part: string;
    /** The most outputs that one of the builds beside it looked for. */
    most: number;
  }
  const { row, part, most }: Props = $props();

  /** What it looked for; null when that was nothing or is not known. */
  const lookups = $derived(row.lookups?.wanted ? row.lookups : null);
  const says = $derived(
    lookups && `${count(lookups.wanted - lookups.found)} of ${count(lookups.wanted)} outputs not found`,
  );
</script>

<li class="row cells of-found">
  <PastRun job={row.job} run={row.run} state={row.state} page={runPage(row.job, row.run, part, 'caches')} />
  {#if lookups}
    <span class="track">
      <span
        class="found"
        role="img"
        aria-label={says}
        title={says}
        style:width={`${String((lookups.wanted / most) * 100)}%`}
      >
        <i style:flex={lookups.found}></i><i style:flex={lookups.wanted - lookups.found}></i>
      </span>
    </span>
    <span>{share(lookups.found, lookups.wanted)}</span>
  {:else}
    <span class="minor unfound">not recorded</span>
  {/if}
  <time class="wide minor">{moment(row.startedAt)}</time>
</li>
