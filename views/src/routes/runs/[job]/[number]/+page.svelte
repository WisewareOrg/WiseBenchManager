<script lang="ts">
	import { bytes, clock, duration, jobHref, percent, short } from '$lib/format';
	import State from '$lib/components/State.svelte';
	import Step from '$lib/components/Step.svelte';

	let { data } = $props();
	const b = $derived(data.build);
	const elapsed = $derived(b ? (b.durationMs ?? data.now - b.startedAt) : 0);
	const logHref = (stage: number, step: number) => `${jobHref(b!.job, b!.number)}/log?stage=${stage}&step=${step}`;
	const junitGroups = $derived.by(() => {
		if (!b?.junit) return [];
		const groups = new Map<string, typeof b.junit.cases>();
		for (const c of b.junit.cases) groups.set(c.group, [...(groups.get(c.group) ?? []), c]);
		return [...groups].sort((x, y) => Number(y[1].some((c) => c.state === 'failed')) - Number(x[1].some((c) => c.state === 'failed')));
	});
</script>

{#if data.failure || !b}
	<h1>Run</h1>
	<p class="notice err" role="alert">{data.failure ?? 'The run could not be loaded.'}. Retrying every few seconds.</p>
{:else}
	<div class="row spread">
		<div>
			<h1>{b.job} #{b.number}</h1>
			<div class="row">
				<State state={b.state} />
				<span class="mono">{b.machine ?? 'board type unknown'}</span>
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

	<h2>Stages</h2>
	<div class="pipeline">
		{#each b.stages as s, i (s.name)}
			<a href="#stage-{i}">
				<div class="row"><State state={s.state} /> <strong>{s.name}</strong></div>
				<div class="small muted">{duration(s.durationMs)}{#if s.agent} · {s.agent}{/if}</div>
			</a>
		{/each}
	</div>

	{#if b.cache}
		<div class="card row" style="margin-top: 1rem; gap: 2rem">
			<div><div class="faint small">Cache hit rate</div><div style="font-size: 1.6rem" class="mono">{percent(b.cache.hitRate)}</div></div>
			<div class="small muted">{b.cache.reused} of {b.cache.wanted} wanted objects found without building, {b.cache.missed} missed.</div>
			<div class="small muted">{b.warnings} warnings · {b.errors} errors</div>
		</div>
	{/if}

	{#each b.stages as s, i (s.name)}
		<h2 id="stage-{i}">{s.name} <State state={s.state} /></h2>
		{#if s.state === 'skipped'}
			<p class="empty">This stage did not run{b.state === 'failed' ? ' because an earlier stage failed' : ''}.</p>
		{:else if !s.steps.length}
			<p class="empty">No steps recorded yet.</p>
		{:else}
			{#each s.steps as step (step.index)}
				<Step {step} now={data.now} logHref={logHref(i, step.index)} />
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
			<details class="step" open={cases.some((c) => c.state === 'failed')}>
				<summary>
					<State state={cases.some((c) => c.state === 'failed') ? 'failed' : 'passed'} />
					<code class="small">{group}</code>
					<span class="faint small">{cases.length} tests</span>
				</summary>
				<div class="body">
					<table>
						<tbody>
							{#each cases as c (c.name)}
								<tr>
									<td style="width: 1%"><State state={c.state} /></td>
									<td class="mono small" style="word-break: break-all">
										{#if c.detail || c.stdout}
											<details open={c.state === 'failed'}>
												<summary>{c.name}</summary>
												{#if c.detail}<pre class="log">{c.detail}</pre>{/if}
												{#if c.stdout}<pre class="log">{c.stdout}</pre>{/if}
											</details>
										{:else}{c.name}{/if}
									</td>
									<td class="right small muted nowrap" style="width: 1%">{duration(c.durationMs)}</td>
								</tr>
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
