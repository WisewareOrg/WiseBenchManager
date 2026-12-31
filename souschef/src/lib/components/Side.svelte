<script lang="ts">
	import { page } from '$app/state';
	import { buildHref, testHref } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import { clock, dur } from '$lib/words';
	import Bar from './Bar.svelte';
	import Mark from './Mark.svelte';
	import type { BuildItem, ComingItem, TestRunItem } from '$lib/types';

	const live = getLive();
	const core = $derived(live.core!);

	interface Row { key: string; href: string | null; state: string; title: string; kind: string; sub: string; at: number | null; end: number | null; progress: number | null; board: string; rank: number; job: string; number: number; warn?: boolean }
	const asBuild = (b: BuildItem): Row => ({ key: `b${b.job}${b.number}${b.board}`, href: buildHref(b.job, b.number, b.board), state: b.state, title: `${b.job} #${b.number}`, kind: b.label, sub: b.board ?? '', at: b.startedAt, end: b.endedAt, progress: b.state === 'running' ? b.progress : null, board: b.board ?? '', rank: b.order, job: b.job, number: b.number });
	const asTest = (t: TestRunItem): Row => ({ key: `t${t.job}${t.number}${t.board}${t.dir}`, href: testHref(t.job, t.number, t.board, t.dir), state: t.state, title: `${t.job} #${t.number}`, kind: t.label, sub: t.board ?? '', at: t.startedAt, end: t.endedAt, progress: t.state === 'running' ? t.progress : null, board: t.board ?? '', rank: t.order, job: t.job, number: t.number });
	const all = $derived([...core.builds.map(asBuild), ...core.tests.map(asTest)].sort((a, b) => (b.at ?? 0) - (a.at ?? 0)));

	/** What holds a step not yet started: the step above, a machine that is taken or offline, or a failure that skips it. */
	function holder(c: ComingItem): { text: string; warn: boolean } {
		if (c.holder.kind !== 'turn') return { text: c.holder.text, warn: false };
		const machines = c.runsOn ? core.agents.filter((a) => a.labels.includes(c.runsOn!)) : [];
		const idle = machines.some((m) => m.state === 'idle');
		if (!machines.length || idle) return { text: machines.length === 1 ? `waits for ${machines[0].name}` : c.holder.text.toLowerCase(), warn: false };
		if (machines.every((m) => m.state === 'offline')) return { text: machines.length === 1 ? `waits for ${machines[0].name}, which is offline` : `waits for ${c.runsOn}, all offline`, warn: true };
		const m = machines.find((x) => x.state === 'busy' && x.running);
		return { text: machines.length === 1 && m?.running ? `waits for ${m.name}, busy with ${m.running.job} #${m.running.number}` : `waits for ${c.runsOn}, all busy`, warn: false };
	}
	const asComing = (c: ComingItem): Row => {
		const h = holder(c);
		return { key: `c${c.job}${c.number}${c.board}${c.step}`, href: null, state: c.holder.kind === 'skipped' ? 'skipped' : 'notreached', title: `${c.job} #${c.number}`, kind: c.label, sub: h.text, at: c.startedAt, end: null, progress: null, board: c.board, rank: c.order, job: c.job, number: c.number, warn: h.warn };
	};

	/** One group per Jenkins run that is running: all its parts, target by target, finished ones too until the run ends. */
	const groups = $derived.by(() => {
		const live = new Set<string>();
		for (const x of [...core.builds, ...core.tests]) if (x.runRunning) live.add(`${x.job}#${x.number}`);
		for (const c of core.coming) live.add(`${c.job}#${c.number}`);
		const by = new Map<string, { job: string; number: number; at: number | null; rows: Row[] }>();
		for (const r of [...all.filter((r) => live.has(`${r.job}#${r.number}`)), ...core.coming.map(asComing)]) {
			const k = `${r.job}#${r.number}`;
			const g = by.get(k) ?? { job: r.job, number: r.number, at: r.at, rows: [] };
			g.rows.push(r);
			g.at = Math.min(g.at ?? Infinity, r.at ?? Infinity);
			by.set(k, g);
		}
		return [...by.values()]
			.map((g) => ({ ...g, boards: [...new Set(g.rows.map((r) => r.board))].sort().map((board) => ({ board, rows: g.rows.filter((r) => r.board === board).sort((a, b) => a.rank - b.rank) })) }))
			.sort((a, b) => (b.at ?? 0) - (a.at ?? 0));
	});
	const finished = $derived(all.filter((r) => !groups.some((g) => g.job === r.job && g.number === r.number)).slice(0, 6));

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
	<a class="brand" href="/">Souschef</a>
	<div class="nav">
		{#each nav as [href, label, d] (href)}
			<a {href} aria-current={on(href) && !page.url.pathname.startsWith('/runs') ? 'page' : undefined} data-sveltekit-preload-data="hover">
				<svg viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><path {d} /></svg>{label}
			</a>
		{/each}
	</div>
	{#snippet link(r: Row)}
		<a class="runlink" href={r.href!} aria-current={here(r.href!) ? 'page' : undefined} data-sveltekit-preload-data="hover">
			<Mark state={r.state} /><b>{r.title}</b>
			<span class="faint">{r.at ? clock(r.at) : ''}</span>
			<span class="sub cut">{r.kind}{r.sub ? `, ${r.sub}` : ''}</span>
		</a>
	{/snippet}
	{#snippet part(r: Row)}
		{@const inner = r.href}
		<svelte:element this={inner ? 'a' : 'div'} class="part" class:tocome={r.state === 'notreached' || r.state === 'skipped'} href={inner ?? undefined} aria-current={inner && here(inner) ? 'page' : undefined} data-sveltekit-preload-data={inner ? 'hover' : undefined}>
			<Mark state={r.state} /><b>{r.kind}</b>
			<span class="faint">{r.state === 'running' && r.at ? dur(live.now - r.at).replace(/ \d+ s$/, '') : r.at && r.end ? dur(r.end - r.at).replace(/ \d+ s$/, '') : ''}</span>
			{#if r.state === 'notreached' || r.state === 'skipped'}<span class="sub {r.warn ? 't-warn' : ''}">{r.sub}</span>{/if}
			{#if r.progress != null}<Bar p={r.progress} />{/if}
		</svelte:element>
	{/snippet}
	{#if groups.length}
		<div>
			<div class="side-head">Running</div>
			{#each groups as g (g.job + g.number)}
				<div class="group">
					<div class="side-head"><b>{g.job} #{g.number}</b><span>{g.at ? dur(live.now - g.at).replace(/ \d+ s$/, '') : ''}</span></div>
					{#each g.boards as b (b.board)}
						<p class="lane-board">{b.board}</p>
						<ol>{#each b.rows as r (r.key)}<li>{@render part(r)}</li>{/each}</ol>
					{/each}
				</div>
			{/each}
		</div>
	{/if}
	{#if finished.length}
		<div><div class="side-head">Finished</div>{#each finished as r (r.key)}{@render link(r)}{/each}</div>
	{/if}
	<div class="sources" role="status">
		<div><span>Jenkins</span><span class:off={live.old}>{status(core.jenkins)}</span></div>
		{#if core.bakery}<div><span>Bakery</span><span class:off={!core.bakery.ok && !!core.bakery.error}>{status(core.bakery)}</span></div>{/if}
	</div>
</nav>
