<script lang="ts">
	import { cacheHitRate, type BitbakeProgress } from '$lib/parse/bitbake';
	import { duration, percent } from '$lib/format';
	import Meter from './Meter.svelte';

	let { p, now, live }: { p: BitbakeProgress; now: number; live: boolean } = $props();
	const hit = $derived(cacheHitRate(p.sstate));
</script>

<div class="stack">
	<div class="row">
		<strong>BitBake</strong>
		<span class="chip {live && p.phase !== 'finished' ? 'running' : 'passed'}">{live && p.phase !== 'finished' ? p.phase : 'finished'}</span>
		{#if p.machine}<span class="muted mono small">{p.machine}</span>{/if}
		{#if p.parse}<span class="faint small">{p.parse.files.toLocaleString()} recipe files, {p.parse.parsed} re-parsed</span>{/if}
	</div>

	{#if p.sstate}
		<div>
			<div class="bar-label">
				<span class="small muted">Build cache: found without building</span>
				<span class="mono small">{p.sstate.local + p.sstate.mirrors} of {p.sstate.wanted} wanted · {percent(hit)}</span>
				<div class="bar ok" role="img" aria-label="cache hit rate {percent(hit)}"><span style="width: {(hit ?? 0) * 100}%"></span></div>
			</div>
			<p class="faint small" style="margin: 0.25rem 0 0">
				local {p.sstate.local}, mirrors {p.sstate.mirrors}, missed {p.sstate.missed}; bitbake reports {p.sstate.matchPct}% match.
			</p>
		</div>
	{/if}

	{#if p.setscene}<Meter done={p.setscene.done} total={p.setscene.total} label="Setscene tasks (restored from cache)" tone="ok" />{/if}
	{#if p.tasks}<Meter done={p.tasks.done} total={p.tasks.total} label="Tasks" />{/if}
	{#if p.summary}
		<p class="small muted" style="margin: 0">
			{p.summary.attempted} tasks attempted: {p.summary.notRerun} did not need to run again,
			{p.summary.attempted - p.summary.notRerun - p.summary.failed} ran, {p.summary.failed} failed.
		</p>
	{/if}

	{#if p.running.length}
		<div>
			<div class="small faint">Compiling now ({p.running.length})</div>
			<ul class="mono small" style="margin: 0.25rem 0 0; padding-left: 1.25rem">
				{#each p.running.slice(0, 12) as r (r.recipe + r.task)}
					<li>{r.recipe} <span class="muted">{r.task}</span>{#if r.since} <span class="faint">{duration(now - r.since)}</span>{/if}</li>
				{/each}
			</ul>
			{#if p.running.length > 12}<div class="faint small">and {p.running.length - 12} more</div>{/if}
		</div>
	{/if}

	{#if p.cachePush}
		<p class="small muted" style="margin: 0">
			Pushed to the cache: {p.cachePush.uploaded} uploaded, {p.cachePush.present} already there, {p.cachePush.failed} failed.
		</p>
	{/if}

	<div class="row small">
		<span class={p.errorCount ? 'chip failed' : 'muted'}>{p.errorCount} errors</span>
		<span class={p.warningCount ? 'chip unstable' : 'muted'}>{p.warningCount} warnings</span>
	</div>
	{#if p.errors.length}
		<details open><summary class="small">Errors</summary><pre class="log">{p.errors.join('\n')}</pre></details>
	{/if}
	{#if p.warnings.length}
		<details><summary class="small">Warnings</summary><pre class="log">{p.warnings.join('\n')}</pre></details>
	{/if}
</div>
