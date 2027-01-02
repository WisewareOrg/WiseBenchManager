<!-- @component Pieces of software, and what set them off, in columns from left to right, with a line from each to
what it leads to. Pointing at one brings out its lines. -->
<script lang="ts">
  import { type Layout, type Node, place } from '#lib/dependencies';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    label: string;
    layout: Layout;
    /** What a name of the layout stands for. */
    nodeOf: (name: string) => Node;
  }
  /** The left edge of a name in columns, and its middle in pixels. */
  interface Spot {
    x: number;
    y: number;
  }
  const { label, layout, nodeOf }: Props = $props();

  /** The height of a line of nodes in pixels, and how much of the width of its column a node takes. */
  const LINE = 28;
  const WIDE = 0.86;

  /** What is pointed at; empty for nothing. */
  let pointed = $state('');

  /** How many columns wide it is: the last one has no room for lines after it. */
  const width = $derived(layout.columns.length - 1 + WIDE);
  const height = $derived(Math.max(...layout.columns.map((column) => column.length)) * LINE);
  const spots = $derived(
    new Map(
      layout.columns.flatMap((column, x) =>
        column.map((name, i) => [name, { x, y: height / 2 + place(i, column) * LINE }] as const),
      ),
    ),
  );
  const nodes = $derived([...spots].map(([key, spot]) => ({ key, ...spot, ...nodeOf(key) })));
  const spotOf = (name: string): Spot[] => [spots.get(name)].filter((spot) => spot !== undefined);
  function curve(a: Spot, b: Spot): string {
    const [start, end, bend] = [a.x + WIDE, b.x, (1 - WIDE) * 0.9];
    return ['M', start, a.y, 'C', start + bend, a.y, end - bend, b.y, end, b.y].join(' ');
  }
  const lines = $derived(
    layout.links.map(([from, to]) => ({
      key: `${from}\n${to}`,
      path: spotOf(from)
        .flatMap((a) => spotOf(to).map((b) => curve(a, b)))
        .join(''),
      near: from === pointed || to === pointed,
    })),
  );
  /** What is brought out: what is pointed at, and what a line joins to it. */
  const near = $derived(new Set([pointed, ...layout.links.flatMap((link) => (link.includes(pointed) ? link : []))]));
</script>

<div class="scrolls">
  <div
    class={['graph', { pointed }]}
    role="group"
    aria-label={label}
    style:--across={width}
    style:height={`${String(height)}px`}
  >
    <svg viewBox={`0 0 ${String(width)} ${String(height)}`} preserveAspectRatio="none" aria-hidden="true">
      {#each lines as { key, path, near: hot } (key)}<path class={{ hot }} d={path} />{/each}
    </svg>
    {#each nodes as { key, x, y, name, look, says, took, failed, pressed, onpress } (key)}
      <button
        class={['node', look, { near: near.has(key) }]}
        style:left={`${String((x / width) * 100)}%`}
        style:top={`${String(y)}px`}
        style:width={`${String((WIDE / width) * 100)}%`}
        aria-label={says ? `${name}, ${says}` : name}
        aria-pressed={pressed}
        title={[name, says, took].filter(Boolean).join(', ')}
        onclick={onpress}
        onpointerenter={() => (pointed = key)}
        onpointerleave={() => (pointed = '')}
        onfocus={() => (pointed = key)}
        onblur={() => (pointed = '')}
      >
        <StandsOut look={failed ? 'red' : null} class="face">
          <span class="cut">{name}</span>
          {#if took}<span class="took">{took}</span>{/if}
        </StandsOut>
      </button>
    {/each}
  </div>
</div>
