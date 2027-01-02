<!-- @component What a value had left of its limit in each of its latest runs, as a line that ends in a dot where
the latest run measured it. -->
<script lang="ts">
  import type { RunLeft } from '#lib/boundary';
  import { dot, trace } from '#lib/graphs';
  import { left } from '#lib/values';

  /** The oldest run first. */
  const { latest }: { latest: RunLeft[] } = $props();

  const HEIGHT = 20;
  /** The room that the dot takes above and below. */
  const EDGE = 4;

  const shares = $derived(latest.map(({ left: share }) => share));
  const known = $derived(shares.filter((share) => share !== null));
  const least = $derived(Math.min(0, ...known));
  const most = $derived(Math.max(0.2, ...known));
  const heightOf = (share: number): number => EDGE + (1 - (share - least) / (most - least)) * (HEIGHT - 2 * EDGE);
  const heights = $derived(shares.map((share) => (share === null ? null : heightOf(share))));
  const last = $derived(shares.at(-1) ?? null);
  const says = $derived(
    `Left, run by run: ${shares.map((share) => (share === null ? 'not recorded' : left(share))).join(', ')}`,
  );
</script>

<svg
  class="left-line wide"
  role="group"
  aria-label={says}
  viewBox={`0 0 ${String(latest.length)} ${String(HEIGHT)}`}
  preserveAspectRatio="none"
>
  <title>{says}</title>
  <path class="line" d={trace(heights)} />
  {#if last !== null}
    <path class="dot" role="img" aria-label={left(last)} d={dot(shares.length - 1, heightOf(last))} />
  {/if}
</svg>
