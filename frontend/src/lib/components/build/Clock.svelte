<!--
  @component The whole build on one axis: how many tasks ran at once and, when the run kept it, how busy the processor
  was.
-->
<script lang="ts">
  import { timeline } from '#lib/buildview';
  import type { BuildRecord } from '#lib/boundary';
  import { dur } from '#lib/words';

  const { record, tall = false }: { record: BuildRecord; tall?: boolean } = $props();
  const axis = $derived(timeline(record));
  const x = (ms: number) => (axis.length ? (ms / axis.length) * 100 : 0);
  const threads = $derived.by(() => {
    const settings: Record<string, string> = record.calls[0]?.settings ?? {};
    const { BB_NUMBER_THREADS: configured } = settings;
    return Number(configured) || Math.max(1, ...record.calls.flatMap((c) => c.load?.tasks ?? []));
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
  const measured = $derived(buckets.some((b) => b.processor.some((p) => p !== null)));
</script>

<div class="clock" style="--row: {row}px">
  <div class="small dim">Tasks at once<br /><span class="faint">of {Math.ceil(threads)}</span></div>
  <div class="track-row" style="height: {row}px">
    {#each buckets as b, i (i)}
      <div class="bars" style="left: {x(b.offset)}%; width: {x(b.width)}%; right: auto">
        {#each b.tasks as t, k (k)}<i style="height: {Math.min(100, (t / threads) * 100)}%" title="{t.toFixed(1)} tasks"
          ></i>{/each}
      </div>
    {/each}
  </div>
  {#if measured}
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
  {/if}
  <div></div>
  <div class="axis" style="height: 20px">
    {#each ticks as t (t)}<span style="left: {x(t)}%">{dur(t) || '0 s'}</span>{/each}
  </div>
</div>
<p class="small faint" style="margin-top: 8px">
  Tasks overlap, so task times added up exceed the build.
  {measured ? 'The processor is full at 95% or more.' : 'This run did not keep how busy the processor was.'}
</p>
