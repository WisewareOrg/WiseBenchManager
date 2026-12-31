<script lang="ts">
	import { bytes, clock, duration, jobHref, percent, short } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import JunitRow from '$lib/components/JunitRow.svelte';
	import State from '$lib/components/State.svelte';
	import Step from '$lib/components/Step.svelte';

	let { data } = $props();
	const live = getLive();
	$effect(() => live.use(data.topic));
	const b = $derived(live.runs[data.topic] ?? data.build);
	const elapsed = $derived(b ? (b.durationMs ?? live.now - b.startedAt) : 0);
	const base = $derived(b ? `/api/runs/${encodeURIComponent(b.job)}/${b.number}` : '');
	const logHref = (id: number) => `${jobHref(b!.job, b!.number)}/log?node=${id}`;
	const machines = $derived(b ? b.lanes.map((l) => l.machine).filter(Boolean).join(', ') : '');
	const junitGroups = $derived.by(() => {
		if (!b?.junit) return [];
		const groups = new Map<string, Array<{ c: (typeof b.junit.cases)[number]; index: number }>>();
		b.junit.cases.forEach((c, index) => groups.set(c.group, [...(groups.get(c.group) ?? []), { c, index }]));
		return [...groups].sort((x, y) => Number(y[1].some((e) => e.c.state === 'failed')) - Number(x[1].some((e) => e.c.state === 'failed')));
	});
</script>

{#if data.failure || !b}
	<h1>Run</h1>
	<p class="notice err" role="alert">{data.failure ?? 'The run could not be loaded.'}.</p>
{:else}
	<div class="row spread">
		<div>
			<h1>{b.job} #{b.number}</h1>
			<div class="row">
				<State state={b.state} />
				<span class="mono">{machines || 'board type unknown'}</span>
				<span class="mono muted">commit {short(b.commit)}</span>
				<span class="muted">{clock(b.startedAt)}</span>
				<span class="muted">{duration(elapsed)}{#if b.state === 'running' && b.estimatedMs} of about {duration(b.estimatedMs)}{/if}</span>
			</div>
			{#if b.commitMessage}<p class="muted" style="margin: 0.5rem 0 0">{b.commitMessage}</p>{/if}
			{#if b.cause}<p class="faint small" style="margin: 0.25rem 0 0">{b.cause}</p>{/if}
		</div>
		<div class="row small">
			<a href="{jobHref(b.job, b.number)}/log">Raw console log</a>
			{#if data.jenkinsLink}<a href={data.jenkinsLink}>Open in Jenkins</a>{/if}
		</div>
	</div>

	{#if Object.keys(b.params).length}
		<p class="small muted mono" style="margin: 0.75rem 0 0">
			{#each Object.entries(b.params) as [k, v] (k)}<span style="margin-right: 1rem">{k}={v === '' ? '""' : v}</span>{/each}
		</p>
	{/if}

	{#if b.failureLines.length}
		<div class="notice err" style="margin-top: 1rem">
			<strong>Why it failed</strong>
			<pre class="log" style="color: var(--text)">{b.failureLines.join('\n')}</pre>
		</div>
	{/if}

	<h2>{b.lanes.length > 1 ? 'Board types' : 'Stages'}</h2>
	<div class="stack">
		{#each b.lanes as lane (lane.machine)}
			<div class="card row" style="gap: 1.5rem">
				{#if b.lanes.length > 1 || lane.machine}
					<div class="row"><State state={lane.state} /><strong class="mono">{lane.machine ?? 'board type unknown'}</strong></div>
				{/if}
				<div class="pipeline">
					{#each b.stages.filter((s) => s.lane === lane.machine) as s (s.id)}
						<a href="#stage-{s.id}">
							<div class="row"><State state={s.state} /> <strong>{s.name}</strong></div>
							<div class="small muted">{s.state === 'running' && s.startedAt ? duration(live.now - s.startedAt) : duration(s.durationMs)}{#if s.agent} · {s.agent}{/if}</div>
						</a>
					{/each}
				</div>
				{#if lane.cache}
					<div>
						<div class="faint small">Cache hit rate</div>
						<div style="font-size: 1.4rem" class="mono">{percent(lane.cache.hitRate)}</div>
						<div class="small muted">{lane.cache.reused} of {lane.cache.wanted} wanted found, {lane.cache.missed} missed</div>
					</div>
				{/if}
			</div>
		{/each}
	</div>
	{#if b.warnings || b.errors}<p class="small muted">{b.warnings} warnings · {b.errors} errors in the BitBake output.</p>{/if}

	{#each b.stages as s (s.id)}
		<h2 id="stage-{s.id}">{s.name} <State state={s.state} /></h2>
		{#if s.state === 'skipped'}
			<p class="empty">This stage did not run{b.state === 'failed' ? ' because an earlier stage failed' : ''}.</p>
		{:else if !s.steps.length}
			<p class="empty">No steps recorded yet.</p>
		{:else}
			{#each s.steps as step (step.id)}
				<Step {step} now={live.now} logHref={logHref(step.id)} detailHref="{base}/step/{step.id}" />
			{/each}
		{/if}
	{/each}

	{#if b.artifacts.length}
		<h2>Archived files</h2>
		<div class="table-wrap">
			<table>
				<tbody>
					{#each b.artifacts as a (a.path)}
						<tr>
							<td class="mono">{a.name}</td>
							<td class="right">{bytes(a.size)}</td>
							<td class="right"><a href="/download/{encodeURIComponent(b.job)}/{b.number}/{a.path}" download>Download</a></td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}

	{#if b.junit}
		<h2>Test report <span class="muted small">({b.junit.total} tests, {b.junit.failed} failed, {b.junit.skipped} skipped; published by Jenkins from JUnit)</span></h2>
		{#each junitGroups as [group, cases] (group)}
			<details class="step" open={cases.some((e) => e.c.state === 'failed')}>
				<summary>
					<State state={cases.some((e) => e.c.state === 'failed') ? 'failed' : 'passed'} />
					<code class="small">{group}</code>
					<span class="faint small">{cases.length} tests</span>
				</summary>
				<div class="body">
					<table>
						<tbody>
							{#each cases as { c, index } (index)}
								<JunitRow {c} href="{base}/case/{index}" />
							{/each}
						</tbody>
					</table>
				</div>
			</details>
		{/each}
	{:else if b.state !== 'running'}
		<h2>Test report</h2>
		<p class="empty">Jenkins holds no test report for this run (no suite reached the publish step).</p>
	{/if}
{/if}
