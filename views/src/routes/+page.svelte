<script lang="ts">
	import { ago, clock, duration, jobHref, short } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import Bitbake from '$lib/components/Bitbake.svelte';
	import Notice from '$lib/components/Notice.svelte';
	import State from '$lib/components/State.svelte';

	const live = getLive();
	const snap = $derived(live.core!);
	const byId = $derived(new Map(snap.running.map((b) => [`${b.job}#${b.number}`, b])));
</script>

<h1>What is happening now</h1>
<p class="muted">Agents and boards, the builds on them, and what waits.</p>
<Notice health={snap.jenkins} now={live.now} what="data" />

<h2>Agents and boards</h2>
{#if snap.agents.length}
	<div class="grid">
		{#each snap.agents as a (a.name)}
			{@const build = a.running ? byId.get(`${a.running.job}#${a.running.number}`) : null}
			{@const lane = build?.lanes.find((l) => l.stages.some((s) => s.agent === a.name))}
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
						{#if lane}<div class="small muted">{lane.doing}</div>{/if}
					</div>
				{:else if a.state === 'idle'}
					<p class="muted small" style="margin: 0">Nothing running.</p>
				{/if}
			</div>
		{/each}
	</div>
{:else}
	<p class="empty">{snap.jenkins.ok ? 'Jenkins reports no agents.' : 'No agent data yet.'}</p>
{/if}

<h2>Waiting</h2>
{#if snap.queue.length}
	<div class="table-wrap">
		<table>
			<thead><tr><th>Job</th><th>Waiting for</th><th>Queued</th></tr></thead>
			<tbody>
				{#each snap.queue as q (q.id)}
					<tr><td>{q.job}</td><td>{q.why}{#if q.stuck} <span class="chip failed">stuck</span>{/if}</td><td>{ago(q.since, live.now)}</td></tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else}
	<p class="empty">Nothing is waiting in the queue.</p>
{/if}

<h2>Running</h2>
{#each snap.running as b (b.job + b.number)}
	<div class="card stack" style="margin-bottom: 1rem">
		<div class="row spread">
			<div class="row">
				<State state="running" />
				<a href={jobHref(b.job, b.number)}><strong>{b.job} #{b.number}</strong></a>
				<span class="mono faint">{short(b.commit)}</span>
			</div>
			<span class="muted">{duration(live.now - b.startedAt)}{#if b.estimatedMs} of about {duration(b.estimatedMs)}{/if}</span>
		</div>
		{#if b.commitMessage}<div class="small muted">{b.commitMessage}</div>{/if}
		{#each b.lanes as lane (lane.machine)}
			<div class="stack" style={b.lanes.length > 1 ? 'border-top: 1px solid var(--line); padding-top: 0.75rem' : ''}>
				<div class="row">
					{#if lane.machine}<strong class="mono">{lane.machine}</strong>{/if}
					{#each lane.stages as s (s.name)}
						<span class="row small"><State state={s.state} /> {s.name}{#if s.agent} <span class="faint">on {s.agent}</span>{/if}</span>
					{/each}
				</div>
				<div class="small muted">{lane.doing}</div>
				{#if lane.bitbake}<Bitbake p={lane.bitbake} now={live.now} live={true} />{/if}
			</div>
		{/each}
	</div>
{:else}
	<p class="empty">No build is running.</p>
{/each}

<h2>Recent builds</h2>
{#if snap.rows.length}
	<div class="table-wrap">
		<table>
			<thead><tr><th>Result</th><th>Build</th><th>Board type</th><th>Commit</th><th>Started</th><th class="right">Duration</th></tr></thead>
			<tbody>
				{#each snap.rows.slice(0, 8) as r (r.job + r.number + r.machine)}
					<tr>
						<td><State state={r.state} /></td>
						<td><a href={jobHref(r.job, r.number)} data-sveltekit-preload-data="hover">{r.job} #{r.number}</a></td>
						<td class="mono">{r.machine ?? '–'}</td>
						<td class="mono">{short(r.commit)}</td>
						<td>{clock(r.startedAt)}</td>
						<td class="right">{r.state === 'running' ? duration(live.now - r.startedAt) : duration(r.durationMs)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else if snap.jenkins.ok}
	<p class="empty">No builds yet.</p>
{/if}
