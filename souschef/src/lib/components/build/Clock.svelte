<script lang="ts">
	import { chainBlocks, timeline } from '$lib/buildview';
	import type { BuildRecord } from '$lib/records';
	import { clock as at, dur, n } from '$lib/words';

	/** The whole build on one axis: the longest chain, how many tasks ran at once, how busy the processor was. */
	let { record, tall = false }: { record: BuildRecord; tall?: boolean } = $props();
	const axis = $derived(timeline(record));
	const x = (ms: number) => (axis.length ? (ms / axis.length) * 100 : 0);
	const threads = $derived(Number(record.calls[0]?.settings.BB_NUMBER_THREADS) || 1);
	const row = $derived(tall ? 72 : 48);
	const ticks = $derived.by(() => {
		const every = [5, 15, 30, 60, 300, 900, 1800].map((s) => s * 1000).find((e) => axis.length / e <= 9) ?? 3600000;
		return Array.from({ length: Math.floor(axis.length / every) + 1 }, (_, i) => i * every);
	});
	const buckets = $derived(
		record.calls.map((c, i) => ({
			offset: axis.offsets[i],
			width: c.duration_ms,
			tasks: c.load?.tasks ?? [],
			processor: c.load?.processor ?? [],
			step: (c.load?.bucket_s ?? 5) * 1000
		}))
	);
</script>

<div class="clock" style="--row: {row}px">
	<div class="small dim">Longest chain</div>
	<div class="track-row" style="height: {row}px">
		{#each record.calls as c, i (c.id)}
			{#each chainBlocks(c, axis.offsets[i]) as b, k (k)}
				{@const w = x(b.end) - x(b.start)}
				<a class="chain-block" href="recipes/{encodeURIComponent(b.recipe)}" style="left: {x(b.start)}%; width: {w}%" title="{b.recipe}: {b.tasks} tasks, {dur(b.end - b.start)}">{#if w > 6}{b.recipe}{/if}</a>
			{/each}
			{#if c.chain.length}<span class="small faint" style="position: absolute; left: {x(axis.offsets[i])}%; top: 4px; padding: 0 6px; display: none">Starting</span>{/if}
		{/each}
	</div>
	<div class="small dim">Tasks at once<br /><span class="faint">of {threads}</span></div>
	<div class="track-row" style="height: {row}px">
		{#each buckets as b, i (i)}
			<div class="bars" style="left: {x(b.offset)}%; width: {x(b.width)}%; right: auto">
				{#each b.tasks as t, k (k)}<i style="height: {Math.min(100, (t / threads) * 100)}%" title="{t.toFixed(1)} tasks"></i>{/each}
			</div>
		{/each}
	</div>
	<div class="small dim">Processor<br /><span class="faint">of 100%</span></div>
	<div class="track-row" style="height: {row}px">
		{#each buckets as b, i (i)}
			<div class="bars cpu" style="left: {x(b.offset)}%; width: {x(b.width)}%; right: auto">
				{#each b.processor as p, k (k)}<i style="height: {p === null ? 0 : Math.min(100, p * 100)}%" title={p === null ? 'not measured' : `${Math.round(p * 100)}%`}></i>{/each}
			</div>
		{/each}
	</div>
	<div></div>
	<div class="axis" style="height: 20px">{#each ticks as t (t)}<span style="left: {x(t)}%">{dur(t) || '0 s'}</span>{/each}</div>
</div>
<p class="small faint" style="margin-top: 8px">Tasks overlap, so task times added up exceed the build. The processor is full at 95% or more.</p>
