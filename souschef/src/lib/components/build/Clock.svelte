<!--
  @component The whole build on one axis: the longest chain, how many tasks ran at once, how busy the processor was.
  `base` is the build's page address, which the recipe links hang from.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { chainBlocks, timeline } from '$lib/buildview';
  import type { BuildRecord } from '$lib/records';
  import { dur } from '$lib/words';

  const { record, base, tall = false }: { record: BuildRecord; base: string; tall?: boolean } = $props();
  const axis = $derived(timeline(record));
  const x = (ms: number) => (axis.length ? (ms / axis.length) * 100 : 0);
  const threads = $derived.by(() => {
    const settings: Record<string, string> = record.calls[0]?.settings ?? {};
    const { BB_NUMBER_THREADS: configured } = settings;
    return Number(configured) || 1;
  });
  const row = $derived(tall ? 72 : 48);
  const ticks = $derived.by(() => {
    const every = [5, 15, 30, 60, 300, 900, 1800].map((s) => s * 1000).find((e) => axis.length / e <= 9) ?? 3600000;
    return Array.from({ length: Math.floor(axis.length / every) + 1 }, (_, i) => i * every);
  });
  const buckets = $derived(
    record.calls.map((c, i) => ({
      offset: axis.offsets.at(i) ?? 0,
      width: c.duration_ms,
      tasks: c.load?.tasks ?? [],
      processor: c.load?.processor ?? [],
      step: (c.load?.bucket_s ?? 5) * 1000,
    })),
  );
</script>

<div class="clock" style="--row: {row}px">
  <div class="small dim">Longest chain</div>
  <div class="track-row" style="height: {row}px">
    {#each record.calls as c, i (c.id)}
      {#each chainBlocks(c, axis.offsets[i]) as b, k (k)}
        {const w = $derived(x(b.end) - x(b.start))}
        <a
          class="chain-block"
          href={resolve(`${base}/recipes/${encodeURIComponent(b.recipe)}`)}
          style="left: {x(b.start)}%; width: {w}%"
          title="{b.recipe}: {b.tasks} tasks, {dur(b.end - b.start)}"
        >
          {#if w > 6}{b.recipe}{/if}
        </a>
      {/each}
      {#if c.chain.length}<span
          class="small faint"
          style="position: absolute; left: {x(axis.offsets.at(i) ?? 0)}%; top: 4px; padding: 0 6px; display: none"
        >
          Starting
        </span>{/if}
    {/each}
  </div>
  <div class="small dim">Tasks at once<br /><span class="faint">of {threads}</span></div>
  <div class="track-row" style="height: {row}px">
    {#each buckets as b, i (i)}
      <div class="bars" style="left: {x(b.offset)}%; width: {x(b.width)}%; right: auto">
        {#each b.tasks as t, k (k)}<i style="height: {Math.min(100, (t / threads) * 100)}%" title="{t.toFixed(1)} tasks"
          ></i>{/each}
      </div>
    {/each}
  </div>
  <div class="small dim">Processor<br /><span class="faint">of 100%</span></div>
  <div class="track-row" style="height: {row}px">
    {#each buckets as b, i (i)}
      <div class="bars cpu" style="left: {x(b.offset)}%; width: {x(b.width)}%; right: auto">
        {#each b.processor as p, k (k)}<i
            style="height: {p === null ? 0 : Math.min(100, p * 100)}%"
            title={p === null ? 'not measured' : `${String(Math.round(p * 100))}%`}
          ></i>{/each}
      </div>
    {/each}
  </div>
  <div></div>
  <div class="axis" style="height: 20px">
    {#each ticks as t (t)}<span style="left: {x(t)}%">{dur(t) || '0 s'}</span>{/each}
  </div>
</div>
<p class="small faint" style="margin-top: 8px">
  Tasks overlap, so task times added up exceed the build. The processor is full at 95% or more.
</p>
