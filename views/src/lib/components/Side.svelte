<script lang="ts">
	import { page } from '$app/state';
	import { buildHref, testHref } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import { clock, dur } from '$lib/words';
	import Bar from './Bar.svelte';
	import Mark from './Mark.svelte';
	import type { BuildItem, TestRunItem } from '$lib/types';

	const live = getLive();
	const core = $derived(live.core!);

	interface Row { key: string; href: string; state: string; title: string; kind: string; sub: string; at: number | null; progress: number | null }
	const asBuild = (b: BuildItem): Row => ({ key: `b${b.job}${b.number}${b.board}`, href: buildHref(b.job, b.number, b.board), state: b.state, title: `${b.job} #${b.number}`, kind: 'Build', sub: b.board ?? '', at: b.startedAt, progress: b.progress });
	const asTest = (t: TestRunItem): Row => ({ key: `t${t.job}${t.number}${t.board}${t.dir}`, href: testHref(t.job, t.number, t.board, t.dir), state: t.state, title: `${t.job} #${t.number}`, kind: t.suite === 'board' ? 'Board tests' : 'Host tests', sub: t.board ?? '', at: t.startedAt, progress: t.progress });
	const all = $derived([...core.builds.map(asBuild), ...core.tests.map(asTest)].sort((a, b) => (b.at ?? 0) - (a.at ?? 0)));
	const running = $derived(all.filter((r) => r.state === 'running'));
	const finished = $derived(all.filter((r) => r.state !== 'running').slice(0, 6));

	const nav = [
		['/', 'Bench', 'M2 5h9M5 9h11M2 13h6'],
		['/builds', 'Builds', 'M3 14V8l6-5 6 5v6zM7 14v-4h4v4'],
		['/tests', 'Tests', 'M3 9l4 4 8-9'],
		['/images', 'Images', 'M3 3h12v12H3zM6.5 3v4m2.5-4v4m2.5-4v4'],
		['/caches', 'Caches', 'M3 4.5c0 1.3 2.7 2.3 6 2.3s6-1 6-2.3-2.7-2.3-6-2.3-6 1-6 2.3zM3 4.5v9c0 1.3 2.7 2.3 6 2.3s6-1 6-2.3v-9']
	] as const;
	const on = (href: string) => (href === '/' ? page.url.pathname === '/' : page.url.pathname === href || page.url.pathname.startsWith(`${href}/`));
	const here = (href: string) => page.url.pathname === href || page.url.pathname.startsWith(`${href}/`);
	const status = (h: { ok: boolean; at: number | null } | null) => (live.lost ? clock(live.heard) : h && !h.ok ? (h.at ? clock(h.at) : 'down') : 'live');
</script>

<nav class="side" aria-label="Main">
	<a class="brand" href="/">Bench views</a>
	<div class="nav">
		{#each nav as [href, label, d] (href)}
			<a {href} aria-current={on(href) && !page.url.pathname.startsWith('/runs') ? 'page' : undefined} data-sveltekit-preload-data="hover">
				<svg viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><path {d} /></svg>{label}
			</a>
		{/each}
	</div>
	{#snippet link(r: Row)}
		<a class="runlink" href={r.href} aria-current={here(r.href) ? 'page' : undefined} data-sveltekit-preload-data="hover">
			<Mark state={r.state} /><b>{r.title}</b>
			<span class="faint">{r.state === 'running' && r.at ? dur(live.now - r.at).replace(/ \d+ s$/, '') : r.at ? clock(r.at) : ''}</span>
			<span class="sub cut">{r.kind}{r.sub ? `, ${r.sub}` : ''}</span>
			{#if r.progress != null}<Bar p={r.progress} />{/if}
		</a>
	{/snippet}
	{#if running.length}
		<div><div class="side-head">Running</div>{#each running as r (r.key)}{@render link(r)}{/each}</div>
	{/if}
	{#if finished.length}
		<div><div class="side-head">Finished</div>{#each finished as r (r.key)}{@render link(r)}{/each}</div>
	{/if}
	<div class="sources" role="status">
		<div><span>Jenkins</span><span class:off={live.old}>{status(core.jenkins)}</span></div>
		{#if core.bakery}<div><span>Bakery</span><span class:off={!core.bakery.ok && !!core.bakery.error}>{status(core.bakery)}</span></div>{/if}
	</div>
</nav>
