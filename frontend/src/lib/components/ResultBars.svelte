<!-- @component The time of each test of a run as bars, in the order they ran, and what their colours mean. Heights go by
the square root of the time, so that short ones can be seen; one that failed is as high as can be. -->
<script lang="ts">
  import type { Result, ResultOutcome } from '#lib/boundary';
  import { since } from '#lib/format';
  import { resultName } from '#lib/names';
  import { fails, timeOf } from '#lib/results';
  import Key from './Key.svelte';

  interface Props {
    results: Result[];
    /** How many tests there are; null when nobody has said. */
    total: number | null;
    now: number;
  }
  const { results, total, now }: Props = $props();

  const HEIGHT = 44;
  const FAILED = { word: 'failed', colour: 'fail' };
  const LOOKS: Record<ResultOutcome, { word: string; colour: string }> = {
    passed: { word: 'passed', colour: 'ok' },
    failed: FAILED,
    error: FAILED,
    skipped: { word: 'skipped', colour: 'off' },
    unfinished: { word: 'unfinished', colour: 'unmade' },
    running: { word: 'on now', colour: 'live' },
  };
  const TO_COME = { word: 'still to come', colour: 'unmade' };

  const ordered = $derived([...results].sort((a, b) => a.order - b.order));
  const count = $derived(Math.max(results.length, total ?? 0));
  const meanings = $derived([
    ...new Set(Object.values(LOOKS).filter((look) => results.some(({ outcome }) => LOOKS[outcome] === look))),
    ...(count > results.length ? [TO_COME] : []),
  ]);
  const root = (result: Result): number =>
    Math.sqrt((result.outcome === 'running' ? since(result.startedAt, now) : result.ms) ?? 0);
  const highest = $derived(Math.max(1, ...results.map((result) => root(result))));
  const height = (result: Result): number => (fails(result) ? HEIGHT : Math.max(4, (root(result) / highest) * HEIGHT));

  function label(result: Result): string {
    const { words, tag } = resultName(result.name);
    const time = timeOf(result, now);
    return [`${words} ${tag}`.trim(), ...new Set([result.outcome, time])].join(', ');
  }
</script>

<div>
  <p class="caption">Time of each test, in the order they ran</p>
  <svg
    role="group"
    aria-label="Time of each test"
    class="bars"
    viewBox={`0 0 ${String(count)} ${String(HEIGHT)}`}
    preserveAspectRatio="none"
    style:--bars={count}
  >
    {#each ordered as result, i (result.order)}
      <rect
        role="img"
        aria-label={label(result)}
        x={i}
        y={HEIGHT - height(result)}
        width="0.86"
        height={height(result)}
        fill={`var(--${LOOKS[result.outcome].colour})`}
      >
        <title>{label(result)}</title>
      </rect>
    {/each}
    <rect x={results.length} y={HEIGHT - 2} width={count - results.length} height="2" fill="var(--unmade)" />
  </svg>
  <Key {meanings} />
</div>
