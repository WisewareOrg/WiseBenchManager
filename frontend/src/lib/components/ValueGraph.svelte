<!-- @component A measured value from run to run as a line, with the limits it had in each run and the last tenth before
each of them. -->
<script lang="ts">
  import type { Limit, Point } from '#lib/boundary';
  import { daysOf } from '#lib/format';
  import { dot, trace } from '#lib/graphs';
  import { runAt } from '#lib/names';
  import { amount, bound, distance, STANDING_COLOURS } from '#lib/values';

  interface Props {
    title: string;
    /** The oldest run first. */
    points: Point[];
  }
  const { title, points }: Props = $props();

  const HEIGHT = 120;

  const limits = $derived(points.flatMap(({ value }) => value?.limits ?? []));
  const figures = $derived([0, ...points.flatMap(({ value }) => value?.value ?? []), ...limits.map((of) => of.bound)]);
  const least = $derived(Math.min(...figures));
  /** The largest figure with some room above it. */
  const most = $derived(least + (Math.max(...figures) - least || 1) * 1.08);
  const heightOf = (figure: number): number => (1 - (figure - least) / (most - least)) * HEIGHT;

  /** The figures written at the left: zero, and the limits of the latest run that had any. */
  const written = $derived.by(() => {
    const limited = points.flatMap(({ value }) => (value?.limits.length ? [value] : []));
    return limited.slice(-1).flatMap(({ limits: latest, unit }) => {
      const bounds = latest.map((of) => of.bound).filter((of) => of !== 0);
      return [0, ...bounds].map((figure) => ({ top: heightOf(figure), says: amount(figure, unit) }));
    });
  });

  /** Each limit of each run, as a line and the last tenth before it from its top down. */
  function drawn({ kind, bound: of }: Limit, run: number): { run: number; line: number; top: number; height: number } {
    const tenth = Math.abs(of) / 10;
    const top = heightOf(kind === 'max' ? of : of + tenth);
    return { run, line: heightOf(of), top, height: heightOf(kind === 'max' ? of - tenth : of) - top };
  }
  const bounds = $derived(points.flatMap(({ value }, run) => value?.limits.map((limit) => drawn(limit, run)) ?? []));

  function label(point: Point): string {
    const { value } = point;
    if (!value) return `${runAt(point)}, not recorded`;
    const { unit } = value;
    const each = value.limits.map((limit) => `${bound(limit, unit)}: ${distance(limit, unit)}`);
    return [runAt(point), amount(value.value, unit), ...(each.length > 0 ? each : ['limit not recorded'])].join(', ');
  }

  const heights = $derived(points.map(({ value }) => value && heightOf(value.value)));
  const days = $derived(daysOf(points.map(({ at }) => at)));
</script>

<div class="sizes" style:--bars={points.length}>
  <div class="scale" style:height={`${String(HEIGHT)}px`}>
    {#each written as { top, says }, i (i)}<span style:top={`${String(top)}px`}>{says}</span>{/each}
  </div>
  <svg
    role="group"
    aria-label={title}
    viewBox={`0 0 ${String(points.length)} ${String(HEIGHT)}`}
    preserveAspectRatio="none"
    style:height={`${String(HEIGHT)}px`}
  >
    <path class="base" d={`M0 ${String(heightOf(0))}H${String(points.length)}`} />
    {#each bounds as { run, line, top, height }, i (i)}
      <rect class="tenth" x={run} y={top} width="1" {height} />
      <path class="bound" d={`M${String(run)} ${String(line)}h1`} />
    {/each}
    <path class="line" d={trace(heights)} />
    {#each points as point, i (i)}
      <g role="img" aria-label={label(point)}>
        <title>{label(point)}</title>
        <path d={`M${String(i)} 0h1v${String(HEIGHT)}h-1z`} fill="transparent" />
        <path
          class="dot"
          d={dot(i, heights[i] ?? null)}
          style:stroke={`var(--${STANDING_COLOURS[point.value?.standing ?? 'within']})`}
        />
      </g>
    {/each}
  </svg>
  <div class="days">
    {#each days as { name, times }, i (i)}
      <span style:grid-column={`span ${String(times)}`}><span>{name}</span></span>
    {/each}
  </div>
</div>
