<!-- @component The course of a build on one axis of time: how much of the machine was in use, and the steps of each
piece of software. A moment can be pointed at, which reads out what was in use then. -->
<script lang="ts">
  import type { Build, BuildDetail } from '#lib/boundary';
  import { duration, share } from '#lib/format';
  import { COLOURS, colourOf, pieces, ticks } from '#lib/builds';
  import { pressed } from '#lib/rows';
  import AndMore from './AndMore.svelte';
  import Key from './Key.svelte';
  import LoadGraph from './LoadGraph.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';
  import TimelineRow from './TimelineRow.svelte';

  interface Props {
    build: Build;
    detail: BuildDetail;
    /** The page that tells why it made its software again. */
    why: string;
  }
  const { build, detail, why }: Props = $props();

  /** How many pieces are shown at first. */
  const FIRST = 24;
  const LONGEST = 'Longest first';
  let order = $state(LONGEST);
  let deep = $state(false);
  /** The piece whose row is open; empty for none. */
  let open = $state('');

  const all = $derived(pieces(detail.steps ?? []));
  const shown = $derived.by(() => {
    const some = deep ? all : all.slice(0, FIRST);
    return order === LONGEST ? some : some.toSorted((a, b) => a.start - b.start);
  });
  const again = $derived(new Set(detail.rebuilt?.map(({ software }) => software)));
  const colours = $derived(
    new Set(shown.flatMap(({ software, steps }) => steps.map((step) => colourOf(step, again.has(software))))),
  );

  const processor = $derived(detail.load?.processor ?? []);
  const memory = $derived(detail.load?.memory ?? []);
  const stretch = $derived(detail.load?.bucketMs ?? 1);
  const from = $derived(build.startedAt ?? Math.min(...all.map(({ start }) => start)));
  /** How long the axis is, in milliseconds; 0 when nothing tells. */
  const length = $derived(
    Math.max(
      build.durationMs ?? 0,
      stretch * processor.length,
      ...(detail.steps ?? []).map(({ start, ms }) => start + ms - from),
    ),
  );

  /** The first stretch of time in which both were recorded, else either; below zero when nothing was. */
  const first = $derived.by(() => {
    const known = (shares: Array<number | null>, i: number): boolean => typeof shares[i] === 'number';
    const both = processor.findIndex((_, i) => known(processor, i) && known(memory, i));
    return both >= 0 ? both : processor.findIndex((_, i) => known(processor, i) || known(memory, i));
  });
  /** The moment that is pointed at, in seconds from the start; undefined for none. */
  let pointed = $state<number>();
  /** The moment that is read out. */
  const moment = $derived(pointed ?? Math.ceil((first * stretch) / 1000));
  const at = $derived(Math.floor(Math.min(moment * 1000, length - 1) / stretch));
  let axis: HTMLElement;

  const inUse = (what: string, one: number | null | undefined): string =>
    typeof one === 'number' ? `${what} ${share(one, 1)}` : `no ${what} figure`;
  const says = $derived(
    `${duration(moment * 1000)}: ${inUse('processor', processor[at])}, ${inUse('memory', memory[at])}`,
  );

  function follow({ clientX }: PointerEvent): void {
    const box = axis.getBoundingClientRect();
    const place = (clientX - box.left) / box.width;
    pointed = Math.round((Math.min(1, Math.max(0, place)) * length) / 1000);
  }
</script>

{#snippet took()}{duration(build.durationMs)}{/snippet}
{#snippet choice()}
  <Switch label="Order" options={[LONGEST, 'By start']} chosen={order} onchoose={(one: string) => (order = one)} />
{/snippet}

<Panel
  title="Timeline"
  figure={took}
  controls={all.length > 1 ? choice : undefined}
  {deep}
  ondeep={all.length > FIRST ? () => (deep = !deep) : undefined}
>
  <div class="timeline" role="presentation" onpointermove={follow} onmouseleave={() => (pointed = undefined)}>
    <LoadGraph title="Processor in use" shares={processor} length={length / stretch} {at} {moment} />
    <LoadGraph title="Memory in use" shares={memory} length={length / stretch} {at} {moment} />
    {#if length > 0}
      <div class="timed minor caption">
        <span></span>
        <span class="on-axis times">
          {#each ticks(length) as tick (tick)}<span style:left={`${String((tick / length) * 100)}%`}>
              {duration(tick)}
            </span>{/each}
        </span>
        <span></span>
      </div>
    {/if}
    {#if detail.steps === null}
      <p class="missing">Not recorded</p>
    {:else if all.length === 0}
      <p class="missing">No step ran.</p>
    {:else}
      <div class="timed heads"><span>Software</span><span>Its steps</span><span>Together</span></div>
      <ul aria-label="Steps by software">
        {#each shown as piece (piece.software)}
          <TimelineRow
            {piece}
            made={again.has(piece.software)}
            {why}
            {from}
            {length}
            open={open === piece.software}
            onpress={() => (open = pressed(open, piece.software))}
          />
        {/each}
      </ul>
      <AndMore all={all.length} shown={shown.length} />
      <Key meanings={COLOURS.filter(({ colour }) => colours.has(colour))} />
    {/if}
    <div class="over" bind:this={axis}>
      {#if first >= 0}
        <i style:left={`${String((moment * 100_000) / length)}%`}></i>
        <input
          type="range"
          aria-label="Moment"
          aria-valuetext={says}
          min="0"
          max={Math.floor(length / 1000)}
          bind:value={() => moment, (second) => (pointed = second)}
        />
      {/if}
    </div>
  </div>
</Panel>
