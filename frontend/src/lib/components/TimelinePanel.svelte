<!-- @component The course of a build on one axis of time: how much of the machine was in use, and the steps of each piece
of software. A moment can be pointed at, which reads out what was in use then. -->
<script lang="ts">
  import type { Build, BuildDetail } from '#lib/boundary';
  import { duration, share } from '#lib/format';
  import { COLOURS, colourOf, pieces, ticks } from '#lib/builds';
  import Key from './Key.svelte';
  import LoadGraph from './LoadGraph.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';
  import TimelineRow from './TimelineRow.svelte';

  const { build, detail }: { build: Build; detail: BuildDetail } = $props();

  const FEW = 24;
  const LONGEST = 'Longest first';
  let order = $state(LONGEST);
  let deep = $state(false);
  /** The piece whose row is open; empty for none. */
  let open = $state('');

  const all = $derived(pieces(detail.steps ?? []));
  const shown = $derived.by(() => {
    const some = deep ? all : all.slice(0, FEW);
    return order === LONGEST ? some : some.toSorted((a, b) => a.start - b.start);
  });
  const again = $derived(new Set(detail.rebuilt?.map(({ software }) => software)));
  const colours = $derived(
    new Set(shown.flatMap(({ software, steps }) => steps.map((step) => colourOf(step, again.has(software))))),
  );

  const from = $derived(build.startedAt ?? Math.min(...all.map(({ start }) => start)));
  /** How long the axis is, in milliseconds; 0 when nothing tells. */
  const length = $derived(
    Math.max(
      build.durationMs ?? 0,
      (detail.load?.bucketMs ?? 0) * (detail.load?.processor.length ?? 0),
      ...(detail.steps ?? []).map(({ start, ms }) => start + ms - from),
    ),
  );

  /** The moment that is pointed at, in seconds from the start; undefined for none. */
  let moment = $state<number>();
  let axis: HTMLElement;
  const at = $derived(
    moment === undefined || !detail.load
      ? undefined
      : Math.floor(Math.min(moment * 1000, length - 1) / detail.load.bucketMs),
  );
  const inUse = (shares: Array<number | null>): string => {
    const one = at === undefined ? null : (shares[at] ?? null);
    return one === null ? 'not recorded' : share(one, 1);
  };
  const says = $derived.by(() => {
    if (moment === undefined || !detail.load) return 'none';
    const { processor, memory } = detail.load;
    return `${duration(moment * 1000)}: processor ${inUse(processor)}, memory ${inUse(memory)}`;
  });

  /** A finger that is lifted leaves the moment as it was. */
  function left({ pointerType }: PointerEvent): void {
    if (pointerType === 'mouse') moment = undefined;
  }

  function follow({ clientX }: PointerEvent): void {
    const box = axis.getBoundingClientRect();
    const place = (clientX - box.left) / box.width;
    moment = place < 0 || place > 1 ? undefined : Math.round((place * length) / 1000);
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
  ondeep={all.length > FEW ? () => (deep = !deep) : undefined}
>
  <div class="timeline" role="presentation" onpointermove={follow} onpointerleave={left}>
    <LoadGraph
      title="Processor in use"
      shares={detail.load?.processor}
      length={length / (detail.load?.bucketMs ?? length)}
      {at}
    />
    <LoadGraph
      title="Memory in use"
      shares={detail.load?.memory}
      length={length / (detail.load?.bucketMs ?? length)}
      {at}
    />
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
            {from}
            {length}
            open={open === piece.software}
            onpress={() => (open = open === piece.software ? '' : piece.software)}
          />
        {/each}
      </ul>
      <Key meanings={COLOURS.filter(({ colour }) => colours.has(colour))} />
    {/if}
    <div class="over" bind:this={axis}>
      {#if moment !== undefined}<i style:left={`${String((moment * 100_000) / length)}%`}></i>{/if}
      {#if detail.load}
        <input
          type="range"
          aria-label="Moment"
          aria-valuetext={says}
          min="0"
          max={Math.floor(length / 1000)}
          bind:value={moment}
        />
      {/if}
    </div>
  </div>
</Panel>
