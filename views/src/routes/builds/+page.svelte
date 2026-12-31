<script lang="ts">
	import { page } from '$app/state';
	import { buildHref } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import { clock, dur, pct, plural, short } from '$lib/words';
	import Mark from '$lib/components/Mark.svelte';

	let { data } = $props();
	const live = getLive();
	const core = $derived(live.core!);
	const boards = $derived([...new Set(core.agents.flatMap((a) => a.labels.filter((l) => l.startsWith(data.boardPrefix)).map((l) => l.slice(data.boardPrefix.length))))].sort());
	const board = $derived(page.url.searchParams.get('board'));
	const list = $derived(core.builds.filter((b) => !board || b.board === board));
	const max = $derived(Math.max(1, ...core.builds.map((b) => b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))));
	const day = (t: number) => (new Date(t).toDateString() === new Date(live.now).toDateString() ? '' : `${new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, `);
</script>

<svelte:head><title>Builds · Bench views</title></svelte:head>

<div class="spread">
	<h1 class="title">Builds</h1>
	<div class="filter" role="group" aria-label="Board">
		<a href="/builds" aria-current={board ? undefined : 'true'}>All boards</a>
		{#each boards as b (b)}<a href="/builds?board={encodeURIComponent(b)}" aria-current={board === b ? 'true' : undefined}>{b}</a>{/each}
	</div>
</div>
<section>
	{#if list.length}
		<div class="rows">
			{#each list as b (`${b.job}${b.number}${b.board}`)}
				{@const ms = b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0)}
				<a class="run-row" href={buildHref(b.job, b.number, b.board)} data-sveltekit-preload-data="hover">
					<Mark state={b.state} />
					<span><b>{b.job} #{b.number}</b><span class="small faint" style="display: block">{b.startedAt ? day(b.startedAt) + clock(b.startedAt) : ''}</span></span>
					<span>
						<span class={b.state === 'failed' ? 't-failed' : b.state === 'running' ? 't-running' : ''}>{b.verdict}</span>
						<span class="small faint" style="display: block">{b.board ?? 'board type unknown'}</span>
					</span>
					<span class="why dim cut" title={b.commitMessage ?? ''}>{b.commitMessage ?? ''}<span class="mono small faint" style="display: block">{short(b.commit)}</span></span>
					<div class="track" title="{b.state}, {dur(ms)}"><i class={b.state} style="width: {pct(ms, max)}%"></i></div>
					<span class="nums">{dur(ms)}</span>
				</a>
			{/each}
		</div>
		<p class="small faint" style="margin-top: 16px">{plural(list.length, 'build')}, every build of the runs Jenkins still holds. Bars share one time scale.</p>
	{:else}
		<p class="empty">{core.jenkins.ok ? 'Jenkins holds no builds yet.' : 'No builds have been read yet.'}</p>
	{/if}
</section>
