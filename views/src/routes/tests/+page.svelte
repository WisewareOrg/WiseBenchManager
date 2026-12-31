<script lang="ts">
	import { page } from '$app/state';
	import { buildHref, testHref } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import { clock, dur, pct, plural, short } from '$lib/words';
	import Mark from '$lib/components/Mark.svelte';

	let { data } = $props();
	const live = getLive();
	const core = $derived(live.core!);
	const boards = $derived([...new Set(core.agents.flatMap((a) => a.labels.filter((l) => l.startsWith(data.boardPrefix)).map((l) => l.slice(data.boardPrefix.length))))].sort());
	const board = $derived(page.url.searchParams.get('board'));
	const suite = $derived(page.url.searchParams.get('suite'));
	const list = $derived(core.tests.filter((b) => (!board || b.board === board) && (!suite || b.suite === suite)));
	const link = (b: string | null, sv: string | null) => `/tests?${[b ? `board=${encodeURIComponent(b)}` : '', sv ? `suite=${sv}` : ''].filter(Boolean).join('&')}`;
	const max = $derived(Math.max(1, ...core.tests.map((b) => b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))));
	const day = (t: number) => (new Date(t).toDateString() === new Date(live.now).toDateString() ? '' : `${new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, `);
</script>

<svelte:head><title>Tests · Bench views</title></svelte:head>

<div class="spread">
	<h1 class="title">Tests</h1>
	<div style="display: flex; gap: 12px; flex-wrap: wrap">
		<div class="filter" role="group" aria-label="Board">
			<a href={link(null, suite)} aria-current={board ? undefined : 'true'}>All boards</a>
			{#each boards as b (b)}<a href={link(b, suite)} aria-current={board === b ? 'true' : undefined}>{b}</a>{/each}
		</div>
		<div class="filter" role="group" aria-label="Where it ran">
			<a href={link(board, null)} aria-current={suite ? undefined : 'true'}>All tests</a>
			<a href={link(board, 'host')} aria-current={suite === 'host' ? 'true' : undefined}>Host</a>
			<a href={link(board, 'board')} aria-current={suite === 'board' ? 'true' : undefined}>Board</a>
		</div>
	</div>
</div>
<section>
	{#if list.length}
		<div class="rows">
			{#each core.coming.filter((c) => c.part !== 'build' && (!board || c.board === board) && (!suite || c.part === suite)) as c (`${c.job}${c.number}${c.board}${c.part}`)}
				<a class="run-row" href={buildHref(c.job, c.number, c.board)}>
					<Mark state="notreached" />
					<span><b>{c.job} #{c.number}</b><span class="small faint" style="display: block">{c.part === 'board' ? 'Board tests' : 'Host tests'}, to come</span></span>
					<span class="dim">{c.reason}<span class="small faint" style="display: block">{c.board}</span></span>
					<span class="why"></span><span></span><span></span>
				</a>
			{/each}
			{#each list as b (`${b.job}${b.number}${b.board}${b.dir}`)}
				{@const ms = b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0)}
				<a class="run-row" href={testHref(b.job, b.number, b.board, b.dir)} data-sveltekit-preload-data="hover">
					<Mark state={b.state} />
					<span><b>{b.job} #{b.number}</b><span class="small faint" style="display: block">{b.suite === 'board' ? 'Board tests' : 'Host tests'}, {b.startedAt ? day(b.startedAt) + clock(b.startedAt) : ''}</span></span>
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
		<p class="small faint" style="margin-top: 16px">{plural(list.length, 'test run')}, every test run of the runs Jenkins still holds. Bars share one time scale.</p>
	{:else}
		<p class="empty">{core.jenkins.ok ? 'Jenkins holds no test runs yet.' : 'No test runs have been read yet.'}</p>
	{/if}
</section>
