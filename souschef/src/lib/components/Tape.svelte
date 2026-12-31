<script lang="ts">
	import { testHref } from '$lib/format';
	import { dur } from '$lib/words';
	import type { TestItem } from '$lib/tests';
	import type { TestRunItem } from '$lib/types';

	/** One cell per test: width is time, height is outcome, so failures stand up. */
	let { list, total, run, selected, ms }: { list: TestItem[]; total: number | null; run: TestRunItem; selected: string | null; ms: boolean } = $props();
	const left = $derived(total ? Math.max(0, total - list.length) : 0);
	const c = (s: string) => list.filter((t) => t.state === s).length;
	const kinds = [['failed', 11, 'fail', 'failed'], ['passed', 7, 'ok', 'passed'], ['skipped', 3, 'line-strong', 'skipped'], ['running', 11, 'live', 'running']] as const;
</script>

<div>
	<div class="tape">
		{#each list as t (t.id + (t.t0 ?? ''))}
			<a class={t.state} href={testHref(run.job, run.number, run.board, run.dir, t.id)} aria-current={selected === t.id ? 'true' : undefined} style="flex-grow: {Math.max(1, Math.round((t.ms ?? 0) / 1000))}" title="{t.name ?? t.suite}{t.tag ? ` ${t.tag}` : ''}: {t.state}{t.ms ? `, ${dur(t.ms)}` : ''}" aria-label="{t.name ?? t.suite} {t.tag ?? ''} {t.state}"></a>
		{/each}
		{#each Array(left) as _, i (i)}<i class="todo" style="flex-grow: 12"></i>{/each}
	</div>
	<div class="spread" style="margin-top: 12px">
		<div class="key">
			{#each kinds as [state, h, col, label] (state)}{#if c(state)}<span><i style="height: {h}px; background: var(--{col})"></i>{c(state)} {label}</span>{/if}{/each}
			{#if left}<span><i style="height: 3px; background: var(--line-strong)"></i>{left} to go</span>{/if}
		</div>
		<span class="small faint">{ms ? 'Width is time taken' : 'One cell per test. This run recorded no times.'}</span>
	</div>
</div>
