<script lang="ts">
	import { ago, clock, duration, jobHref, short } from '$lib/format';
	import Notice from '$lib/components/Notice.svelte';
	import State from '$lib/components/State.svelte';
	import Bitbake from '$lib/components/Bitbake.svelte';
	import Meter from '$lib/components/Meter.svelte';
	import { countOutcomes } from '$lib/parse/pytest';
	import type { BuildView } from '$lib/types';

	let { data } = $props();
	const nodes = $derived(data.nodes.ok ? data.nodes.data : (data.nodes.stale?.data ?? null));
	const rows = $derived(data.rows.ok ? data.rows.data : (data.rows.stale?.data ?? []));
	const byId = $derived(new Map(data.running.map((b) => [`${b.job}#${b.number}`, b])));

	/** The one thing worth saying about where a live build is. */
	function where(b: BuildView): string {
		const stage = [...b.stages].reverse().find((s) => s.state === 'running') ?? b.stages.at(-1);
		const step = stage?.steps.findLast((s) => s.state === 'running');
		if (!stage) return 'starting';
		if (step?.bitbake) {
			const p = step.bitbake;
			if (p.phase === 'setscene' && p.setscene) return `${stage.name}: restoring from cache ${p.setscene.done}/${p.setscene.total}`;
			if (p.tasks) return `${stage.name}: task ${p.tasks.done}/${p.tasks.total}`;
			return `${stage.name}: bitbake ${p.phase}`;
		}
		if (step?.pytest) {
			const c = countOutcomes(step.pytest);
			const n = c.passed + c.failed + c.error + c.skipped;
			return `${stage.name}: ${step.pytest.current ? step.pytest.current : `tests ${n}/${step.pytest.selected ?? '?'}`}`;
		}
		return `${stage.name}: ${step?.command ?? 'starting'}`;
	}
</script>

<h1>What is happening now</h1>
<p class="muted">Agents and boards, the builds on them, and what waits.</p>
<Notice source={data.nodes} now={data.now} what="agent data" />

<h2>Agents and boards</h2>
{#if nodes && nodes.agents.length}
	<div class="grid">
		{#each nodes.agents as a (a.name)}
			{@const build = a.running ? byId.get(`${a.running.job}#${a.running.number}`) : null}
			<div class="card stack">
				<div class="row spread">
					<h3>{a.name}</h3>
					<State state={a.state} />
				</div>
				<div class="row small">{#each a.labels as l (l)}<span class="faint mono">{l}</span>{/each}</div>
				{#if a.offlineReason}<p class="small muted" style="margin: 0">{a.offlineReason}</p>{/if}
				{#if a.running}
					<div>
						<a href={jobHref(a.running.job, a.running.number)}>{a.running.display}</a>
						{#if build}<div class="small muted">{where(build)}</div>{/if}
					</div>
				{:else if a.state === 'idle'}
					<p class="muted small" style="margin: 0">Nothing running.</p>
				{/if}
			</div>
		{/each}
	</div>
{:else if !nodes}
	<p class="empty">No agent data.</p>
{:else}
	<p class="empty">Jenkins reports no agents.</p>
{/if}

<h2>Waiting</h2>
{#if nodes && nodes.queue.length}
	<div class="table-wrap">
		<table>
			<thead><tr><th>Job</th><th>Waiting for</th><th>Queued</th></tr></thead>
			<tbody>
				{#each nodes.queue as q (q.id)}
					<tr><td>{q.job}</td><td>{q.why}{#if q.stuck} <span class="chip failed">stuck</span>{/if}</td><td>{ago(q.since, data.now)}</td></tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else}
	<p class="empty">{nodes ? 'Nothing is waiting in the queue.' : 'Queue unknown.'}</p>
{/if}

<h2>Running</h2>
{#each data.running as b (b.job + b.number)}
	{@const elapsed = data.now - b.startedAt}
	<div class="card stack" style="margin-bottom: 1rem">
		<div class="row spread">
			<div class="row">
				<State state="running" />
				<a href={jobHref(b.job, b.number)}><strong>{b.job} #{b.number}</strong></a>
				<span class="mono muted">{b.machine ?? ''}</span>
				<span class="mono faint">{short(b.commit)}</span>
			</div>
			<span class="muted">{duration(elapsed)}{#if b.estimatedMs} of about {duration(b.estimatedMs)}{/if}</span>
		</div>
		{#if b.commitMessage}<div class="small muted">{b.commitMessage}</div>{/if}
		<div class="row">
			{#each b.stages as s (s.name)}
				<span class="row small"><State state={s.state} /> {s.name}{#if s.agent} <span class="faint">on {s.agent}</span>{/if}</span>
			{/each}
		</div>
		<div class="small muted">{where(b)}</div>
		{#each b.stages.flatMap((s) => s.steps).filter((s) => s.state === 'running' && s.bitbake) as step (step.index + step.command)}
			<Bitbake p={step.bitbake!} now={data.now} live={true} />
		{/each}
	</div>
{:else}
	<p class="empty">No build is running.</p>
{/each}

<h2>Recent builds</h2>
<Notice source={data.rows} now={data.now} what="build list" />
{#if rows.length}
	<div class="table-wrap">
		<table>
			<thead><tr><th>Result</th><th>Build</th><th>Board type</th><th>Commit</th><th>Started</th><th class="right">Duration</th></tr></thead>
			<tbody>
				{#each rows.slice(0, 8) as r (r.job + r.number)}
					<tr>
						<td><State state={r.state} /></td>
						<td><a href={jobHref(r.job, r.number)}>{r.job} #{r.number}</a></td>
						<td class="mono">{r.machine ?? '–'}</td>
						<td class="mono">{short(r.commit)}</td>
						<td>{clock(r.startedAt)}</td>
						<td class="right">{r.state === 'running' ? duration(data.now - r.startedAt) : duration(r.durationMs)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else if data.rows.ok}
	<p class="empty">No builds yet.</p>
{/if}
