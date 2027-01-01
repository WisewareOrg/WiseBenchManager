<!-- @component How long each build took, in the order they were built, and what the colours mean where there are several. -->
<script lang="ts">
  import type { PartState, PastBuild } from '#lib/boundary';
  import { daysOf, duration, moment } from '#lib/format';
  import { runName } from '#lib/names';
  import Key from './Key.svelte';

  /** The builds, the oldest first. */
  const { builds }: { builds: PastBuild[] } = $props();

  const HEIGHT = 108;
  const COLOURS: Partial<Record<PartState, string>> = { passed: 'amount', failed: 'fail', stopped: 'off' };
  const colourOf = (state: PartState): string => COLOURS[state] ?? 'unmade';

  const longest = $derived(Math.max(1, ...builds.map(({ durationMs }) => durationMs ?? 0)));
  const days = $derived(daysOf(builds.map(({ at }) => at)));
  const states = $derived([...new Set(builds.filter((one) => one.durationMs !== null).map(({ state }) => state))]);
  const bars = $derived(
    builds.map(({ job, run, at, state, durationMs }) => ({
      says: [runName(job, run), moment(at), duration(durationMs), ...(state === 'passed' ? [] : [state])].join(', '),
      bar: durationMs === null ? 0 : Math.max(2, (durationMs / longest) * HEIGHT),
      colour: colourOf(state),
    })),
  );
</script>

<div>
  <div class="sizes" style:--bars={builds.length}>
    <div class="scale" style:height={`${String(HEIGHT)}px`}>
      <span>{duration(longest)}</span>
      <span style:top={`${String(HEIGHT)}px`}>0</span>
    </div>
    <svg
      role="group"
      aria-label="Build time"
      viewBox={`0 0 ${String(builds.length)} ${String(HEIGHT)}`}
      preserveAspectRatio="none"
      style:height={`${String(HEIGHT)}px`}
    >
      {#each bars as { says, bar, colour }, i (i)}
        <g role="img" aria-label={says}>
          <title>{says}</title>
          <rect x={i} y="0" width="1" height={HEIGHT} fill="transparent" />
          <rect x={i + 0.05} y={HEIGHT - bar} width="0.9" height={bar} fill={`var(--${colour})`} />
        </g>
      {/each}
      <path class="base" d={`M0 ${String(HEIGHT)}H${String(builds.length)}`} />
    </svg>
    <div class="days">
      {#each days as { name, times }, i (i)}
        <span style:grid-column={`span ${String(times)}`}><span>{name}</span></span>
      {/each}
    </div>
  </div>
  {#if states.length > 1}<Key meanings={states.map((state) => ({ word: state, colour: colourOf(state) }))} />{/if}
</div>
