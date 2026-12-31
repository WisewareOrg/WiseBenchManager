<script lang="ts">
	import { ago, bytes, clock, goDuration, jobHref, percent } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import Notice from '$lib/components/Notice.svelte';
	import State from '$lib/components/State.svelte';

	let { data } = $props();
	const live = getLive();
	$effect(() => live.use('caches'));
	const snapshot = $derived(live.caches ?? data.caches);
	const c = $derived(snapshot.data);
	const rows = $derived(live.core!.rows.filter((r) => r.cache));
</script>

<h1>Caches</h1>
<p class="muted">
	What bakery holds, how recent builds used it, and what its garbage collector has done.
	{#if data.bakeryLink}<a href={data.bakeryLink}>Open bakery</a>{/if}
</p>
<Notice health={snapshot.health} now={live.now} what="bakery data" />

{#if c}
	<h2>Held by bakery</h2>
	{#each c.projects as p (p.slug)}
		<h3 style="margin-top: 1.25rem">{p.slug}{#if p.name !== p.slug} <span class="faint small">{p.name}</span>{/if}</h3>
		{#if p.usage?.length}
			<div class="table-wrap" style="margin-top: 0.5rem">
				<table>
					<thead><tr><th>Cache</th><th class="right">Objects</th><th class="right">Logical size</th><th>Measured</th><th>Keeps for</th><th>Quota</th></tr></thead>
					<tbody>
						{#each p.usage as u (u.kind)}
							{@const cfg = p.backends?.find((b) => b.kind === u.kind)}
							<tr>
								<td><strong>{u.kind}</strong>{#if cfg && !cfg.enabled} <span class="chip skipped">disabled</span>{/if}</td>
								{#if u.measured_at}
									<td class="right mono">{u.objects_count?.toLocaleString() ?? '–'}</td>
									<td class="right mono">{bytes(u.logical_bytes)}</td>
									<td class="muted">{ago(Date.parse(u.measured_at), live.now)}</td>
								{:else}
									<td colspan="3" class="unavailable">bakery reports no usage for this cache{u.kind === 'hashserv' ? ' (the hash-equivalence database has no size or count in its API)' : ' yet'}</td>
								{/if}
								<td>{goDuration(u.retention_window)}</td>
								<td>{u.quota_bytes === null ? 'none set' : bytes(u.quota_bytes)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{:else}
			<p class="empty">{p.usage === null ? 'This account cannot read this project\'s usage.' : 'No caches configured for this project.'}</p>
		{/if}
	{:else}
		<p class="empty">No projects found in the organisation.</p>
	{/each}
	<p class="faint small">Sizes are bakery's logical sizes, not disk use. Bakery measures usage when a project is read at most once a minute, so figures lag uploads by up to that long.</p>

	<h2>Garbage collection</h2>
	{#if c.instance}
		<p class="small muted">
			Collector {c.instance.gc_enabled ? 'enabled' : 'disabled'} · sweeps every {goDuration(c.instance.gc_interval)} ·
			grace period {goDuration(c.instance.gc_grace_period)} · bakery {c.instance.version}
		</p>
	{:else}
		<p class="unavailable small">Instance settings need a site administrator; this account cannot read them.</p>
	{/if}
	{#if c.gcActivity?.length}
		<div class="table-wrap">
			<table>
				<thead><tr><th>Run</th><th>Status</th><th>Started</th><th>Finished</th><th class="right">Objects deleted</th><th class="right">Bytes freed</th></tr></thead>
				<tbody>
					{#each c.gcActivity as g (g.run_id)}
						<tr>
							<td class="mono">#{g.run_id}</td>
							<td><State state={g.status === 'succeeded' ? 'passed' : g.status === 'failed' ? 'failed' : 'running'} label={g.status} /></td>
							<td>{clock(Date.parse(g.started_at))}</td>
							<td>{g.finished_at ? clock(Date.parse(g.finished_at)) : '–'}</td>
							<td class="right mono">{g.backends.reduce((n, b) => n + b.objects_deleted, 0).toLocaleString()}</td>
							<td class="right mono">{bytes(g.backends.reduce((n, b) => n + b.bytes_freed, 0))}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{:else if c.gcActivity}
		<p class="empty">The collector has not run for this organisation.</p>
	{:else}
		<p class="unavailable small">This account cannot read the organisation's collection history.</p>
	{/if}
{/if}

<h2>Use by recent builds</h2>
<p class="small muted">What each build's own log says: how many cache objects it wanted, how many it found, and what it pushed back.</p>
{#if rows.length}
	<div class="table-wrap">
		<table>
			<thead><tr><th>Build</th><th>Board type</th><th class="right">Wanted</th><th class="right">Found</th><th class="right">Missed</th><th>Hit rate</th><th class="right">Pushed</th><th class="right">Already there</th><th class="right">Push failed</th></tr></thead>
			<tbody>
				{#each rows as r (r.job + r.number + r.machine)}
					<tr>
						<td><a href={jobHref(r.job, r.number)}>{r.job} #{r.number}</a></td>
						<td class="mono">{r.machine ?? '–'}</td>
						<td class="right mono">{r.cache!.wanted}</td>
						<td class="right mono">{r.cache!.reused}</td>
						<td class="right mono">{r.cache!.missed}</td>
						<td class="mono">{percent(r.cache!.hitRate)}</td>
						{#if r.cache!.push}
							<td class="right mono">{r.cache!.push.uploaded}</td>
							<td class="right mono">{r.cache!.push.present}</td>
							<td class="right mono" style={r.cache!.push.failed ? 'color: var(--err)' : ''}>{r.cache!.push.failed}</td>
						{:else}
							<td colspan="3" class="unavailable">no push step in this build</td>
						{/if}
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else}
	<p class="empty">No build log shows cache use yet.</p>
{/if}
<p class="faint small">
	Request counts and hit rates measured by bakery itself are on its metrics endpoint, which this app cannot reach, so they are not shown.
	"Found" counts local and mirror hits together; bitbake does not say which of them bakery served.
</p>
