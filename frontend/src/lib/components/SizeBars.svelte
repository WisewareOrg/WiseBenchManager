<!-- @component A size from image to image: a bar for each, and below it how much it changed, on a scale of its own, since
a small change cannot be seen in the bars. -->
<script lang="ts">
  import { day, growth, moment, size } from '#lib/format';
  import { runName } from '#lib/names';
  import { type Sized, steps } from '#lib/sizes';

  interface Props {
    title: string;
    /** The oldest first. */
    sizes: Sized[];
  }
  const { title, sizes }: Props = $props();

  /** The heights of the bars, and of the changes up and down. */
  const BARS = 86;
  const CHANGE = 22;
  const GAP = 8;

  const changes = $derived(steps(sizes));
  const largest = $derived(Math.max(1, ...sizes.map(({ bytes }) => bytes ?? 0)));
  const up = $derived(Math.max(0, ...changes.map((change) => change ?? 0)));
  const down = $derived(Math.max(0, ...changes.map((change) => -(change ?? 0))));
  const most = $derived(Math.max(up, down));
  /** Where the line lies from which the changes go up and down. */
  const line = BARS + GAP + CHANGE;
  const height = $derived(most > 0 ? line + CHANGE : BARS);

  const tall = (amount: number, of: number, room: number): number =>
    amount === 0 ? 0 : Math.max(2, (amount / of) * room);

  function label({ job, run, at, bytes, held }: Sized, change: number | null): string {
    const words = [runName(job, run), moment(at)];
    if (bytes === null) return [...words, 'not recorded'].join(', ');
    words.push(held ? size(bytes) : 'not in it');
    if (change === 0 && held) words.push('the same as the image before');
    if (change) words.push(`${growth(change)} since the image before`);
    return words.join(', ');
  }

  const bars = $derived(
    sizes.map((of, i) => {
      const change = changes[i] ?? null;
      const step = tall(Math.abs(change ?? 0), most, CHANGE);
      return {
        says: label(of, change),
        bar: tall(of.bytes ?? 0, largest, BARS),
        step,
        from: (change ?? 0) > 0 ? line - step : line,
      };
    }),
  );

  /** The days on which the images were built, each with how many there are of it. */
  const days = $derived.by(() => {
    const found: Array<{ name: string; images: number }> = [];
    for (const name of sizes.map(({ at }) => day(at))) {
      const last = found.at(-1);
      if (last?.name === name) last.images++;
      else found.push({ name, images: 1 });
    }
    return found;
  });
</script>

<div class="sizes" style:--bars={sizes.length}>
  <div class="scale" style:height={`${String(height)}px`}>
    <span>{size(largest)}</span>
    <span style:top={`${String(BARS)}px`}>0</span>
    {#if up > 0}<span style:top={`${String(line - CHANGE / 2)}px`}>{growth(up)}</span>{/if}
    {#if down > 0}<span style:top={`${String(line + CHANGE / 2)}px`}>{growth(-down)}</span>{/if}
  </div>
  <svg
    role="group"
    aria-label={title}
    viewBox={`0 0 ${String(sizes.length)} ${String(height)}`}
    preserveAspectRatio="none"
    style:height={`${String(height)}px`}
  >
    {#each bars as { says, bar, step, from }, i (i)}
      <g role="img" aria-label={says}>
        <title>{says}</title>
        <rect x={i} y="0" width="1" {height} fill="transparent" />
        <rect x={i + 0.05} y={BARS - bar} width="0.9" height={bar} fill="var(--amount)" />
        <rect x={i + 0.05} y={from} width="0.9" height={step} fill="var(--amount)" />
      </g>
    {/each}
    <path class="base" d={`M0 ${String(BARS)}H${String(sizes.length)}`} />
    {#if most > 0}<path class="base" d={`M0 ${String(line)}H${String(sizes.length)}`} />{/if}
  </svg>
  <div class="days">
    {#each days as { name, images }, i (i)}
      <span style:grid-column={`span ${String(images)}`}><span>{name}</span></span>
    {/each}
  </div>
</div>
