<!-- @component The space that each build cache takes, and what it can still take in. -->
<script lang="ts">
  import type { Cache } from '#lib/boundary';
  import { clock, size } from '#lib/format';
  import Gauge from './Gauge.svelte';
  import Panel from './Panel.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    /** Null until bakery has said which there are. */
    caches: Cache[] | null;
  }
  const { caches }: Props = $props();

  const KINDS: Partial<Record<string, string>> = { sstate: 'Shared state', downloads: 'Downloads' };

  /** What a cache can still take in; nothing is said of one that has never been read. */
  function roomOf({ bytes, left }: Cache): string {
    if (bytes === null) return '';
    return left === null ? 'no limit set' : `${size(left)} left`;
  }
</script>

<Panel title="Build caches" columns={8}>
  {#if caches}
    {#if caches.length > 0}
      <ul class="caches" aria-label="Build caches">
        {#each caches as cache (`${cache.project} ${cache.kind}`)}
          <li>
            {#snippet what()}
              <span class="stack">
                <b>{KINDS[cache.kind] ?? cache.kind}</b>
                <span class="of">{cache.project}</span>
                <span>{roomOf(cache)}</span>
              </span>
            {/snippet}
            {#if cache.bytes === null}
              <div class="card gauge"><span class="large missing">Not read</span>{@render what()}</div>
            {:else if cache.left === null}
              <div class="card gauge"><b class="large">{size(cache.bytes)}</b>{@render what()}</div>
            {:else}
              <Gauge share={cache.bytes / (cache.bytes + cache.left)} figure={size(cache.bytes)} colour="amount">
                {@render what()}
              </Gauge>
            {/if}
            {#if cache.stale && cache.at !== null}
              <StandsOut look="yellow" class="chip">
                {`Not read since ${clock(cache.at)}, may be out of date`}
              </StandsOut>
            {/if}
          </li>
        {/each}
      </ul>
    {:else}
      <p class="missing">There is no build cache.</p>
    {/if}
  {:else}
    <p class="missing">Not read</p>
  {/if}
</Panel>
