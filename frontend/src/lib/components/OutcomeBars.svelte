<!-- @component Times of tests as bars, coloured by how each ended. Heights go by the square root of the time, so that
short ones can be seen; one that failed is as high as can be. -->
<script lang="ts">
  import type { ResultOutcome } from '#lib/boundary';
  import { fails, OUTCOMES } from '#lib/results';

  interface Props {
    title: string;
    /** One that hears of a press is a button. */
    bars: Array<{ says?: string; outcome: ResultOutcome; ms: number | null; onpress?: () => void }>;
    /** How many more there will be. */
    toCome?: number;
    /** Whether it is a single picture, whose title says all there is to say. */
    whole?: boolean;
  }
  const { title, bars, toCome = 0, whole = false }: Props = $props();

  const HEIGHT = 44;
  const count = $derived(bars.length + toCome);
  const longest = $derived(Math.max(1, ...bars.map(({ ms }) => ms ?? 0)));
  const drawn = $derived(
    bars.map((bar) => ({
      ...bar,
      height: fails(bar) ? HEIGHT : Math.max(4, Math.sqrt((bar.ms ?? 0) / longest) * HEIGHT),
    })),
  );
</script>

<svg
  role={whole ? 'img' : 'group'}
  aria-label={title}
  class="bars"
  viewBox={`0 0 ${String(count)} ${String(HEIGHT)}`}
  preserveAspectRatio="none"
  style:--bars={count}
>
  {#if whole}<title>{title}</title>{/if}
  {#each drawn as { says, outcome, height, onpress }, i (i)}
    {#if onpress}
      <g
        class="press"
        role="button"
        tabindex="0"
        aria-label={says}
        onclick={onpress}
        onkeydown={(event) => {
          if (event.key !== 'Enter' && event.key !== ' ') return;
          event.preventDefault();
          onpress();
        }}
      >
        <title>{says}</title>
        <rect x={i} y={HEIGHT - height} width="0.86" {height} fill={`var(--${OUTCOMES[outcome].colour})`} />
        <rect class="over-bar" x={i} width="1" height={HEIGHT} />
      </g>
    {:else}
      <rect
        role={whole ? undefined : 'img'}
        aria-label={says}
        x={i}
        y={HEIGHT - height}
        width="0.86"
        {height}
        fill={`var(--${OUTCOMES[outcome].colour})`}
      >
        {#if says}<title>{says}</title>{/if}
      </rect>
    {/if}
  {/each}
  {#if toCome > 0}<rect x={bars.length} y={HEIGHT - 2} width={toCome} height="2" fill="var(--unmade)" />{/if}
</svg>
