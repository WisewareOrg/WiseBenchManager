<!-- @component A graph with a column of width 1 for each run, build or image: its scale at the left, and the days
below. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { daysOf } from '#lib/format';

  interface Props {
    title: string;
    /** When each of them was, the oldest first. */
    times: number[];
    height: number;
    /** What is written at the left, and how far down. */
    scale: Array<{ says: string; top: number }>;
    /** What is drawn in the columns. */
    children: Snippet;
  }
  const { title, times, height, scale, children }: Props = $props();
</script>

<div class="sizes" style:--bars={times.length}>
  <div class="scale" style:height={`${String(height)}px`}>
    {#each scale as { says, top }, i (i)}<span style:top={`${String(top)}px`}>{says}</span>{/each}
  </div>
  <svg
    role="group"
    aria-label={title}
    viewBox={`0 0 ${String(times.length)} ${String(height)}`}
    preserveAspectRatio="none"
    style:height={`${String(height)}px`}
  >
    {@render children()}
  </svg>
  <div class="days">
    {#each daysOf(times) as day, i (i)}
      <span style:grid-column={`span ${String(day.times)}`}><span>{day.name}</span></span>
    {/each}
  </div>
</div>
