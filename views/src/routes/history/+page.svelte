<script lang="ts">
	import { clock, duration, jobHref, percent, short } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import Notice from '$lib/components/Notice.svelte';
	import State from '$lib/components/State.svelte';
	import type { BuildRow } from '$lib/types';

	const live = getLive();
	const snap = $derived(live.core!);
	const rows = $derived(snap.rows);
	const groups = $derived.by(() => {
		const by = new Map<string, BuildRow[]>();
		for (const r of rows) by.set(r.machine ?? 'board type unknown', [...(by.get(r.machine ?? 'board type unknown') ?? []), r]);
		return [...by].sort(([a], [b]) => a.localeCompare(b));
	});
	const finished = (r: BuildRow) => r.state !== 'running' && r.durationMs !== null;
	const median = (xs: number[]) => (xs.length ? [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)] : null);
</script>

<h1>History per board type</h1>
<p class="muted">Every build Jenkins still holds, grouped by the board type it built for. Bars are scaled within each group.</p>
<Notice health={snap.jenkins} now={live.now} what="build list" />

{#each groups as [machine, list] (machine)}
	{@const done = list.filter(finished)}
	{@const longest = Math.max(1, ...done.map((r) => r.durationMs ?? 0))}
	{@const hits = list.map((r) => r.cache?.hitRate).filter((x): x is number => x != null)}
	<h2>{machine}</h2>
	<p class="small muted">
		{list.length} builds · {list.filter((r) => r.state === 'passed').length} passed · {list.filter((r) => r.state === 'failed').length} failed ·
		median duration {duration(median(done.map((r) => r.durationMs!)))} ·
		mean cache hit {hits.length ? percent(hits.reduce((a, b) => a + b, 0) / hits.length) : '–'}
	</p>
	<div class="table-wrap">
		<table>
			<thead>
				<tr>
					<th>Result</th><th>Build</th><th>Commit</th><th>Started</th><th>Duration</th>
					<th>Image</th><th>Board</th><th>Cache hit</th><th>Tests</th>
				</tr>
			</thead>
			<tbody>
				{#each list as r (r.job + r.number + r.machine)}
					<tr>
						<td><State state={r.state} /></td>
						<td><a href={jobHref(r.job, r.number)} data-sveltekit-preload-data="hover">{r.job} #{r.number}</a>{#if r.shared} <span class="faint small" title="This run also covers other board types">shared run</span>{/if}</td>
						<td title={r.commitMessage ?? ''}><span class="mono">{short(r.commit)}</span></td>
						<td class="nowrap">{clock(r.startedAt)}</td>
						<td style="min-width: 9rem">
							{#if r.state === 'running'}<span class="muted">running {duration(live.now - r.startedAt)}</span>
							{:else}
								<div class="small mono">{duration(r.durationMs)}</div>
								<div class="bar {r.state === 'failed' ? 'err' : ''}"><span style="width: {((r.durationMs ?? 0) / longest) * 100}%"></span></div>
							{/if}
						</td>
						<td>{#if r.stageState.image}<State state={r.stageState.image} label={r.stageState.image === 'running' ? 'running' : duration(r.stageMs.image)} />{:else}<span class="faint">–</span>{/if}</td>
						<td>
							{#if r.boardState}<State state={r.boardState} label={r.boardState === 'running' ? 'running' : duration(r.stageMs.board ?? null)} />{:else}<span class="faint">not run</span>{/if}
						</td>
						<td style="min-width: 8rem">
							{#if r.cache?.hitRate != null}
								<div class="small mono">{percent(r.cache.hitRate)} <span class="faint">({r.cache.reused}/{r.cache.wanted})</span></div>
								<div class="bar ok"><span style="width: {r.cache.hitRate * 100}%"></span></div>
							{:else}<span class="unavailable">no build output</span>{/if}
						</td>
						<td class="mono small nowrap">
							{#if r.tests}<span title="passed">{r.tests.passed} ✓</span>{#if r.tests.failed}<span style="color: var(--err); margin-left: 0.6rem" title="failed">{r.tests.failed} ✕</span>{/if}{#if r.tests.skipped}<span class="faint" style="margin-left: 0.6rem" title="skipped">{r.tests.skipped} ○</span>{/if}{:else}<span class="faint">–</span>{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else}
	{#if snap.jenkins.ok}<p class="empty">Jenkins holds no builds yet.</p>{/if}
{/each}
