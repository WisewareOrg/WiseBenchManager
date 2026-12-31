<script lang="ts">
	import { buildHref, testHref } from '$lib/format';
	import { getLive } from '$lib/live.svelte';
	import { clock, plural, short, size } from '$lib/words';
	import Bar from '$lib/components/Bar.svelte';
	import Mark from '$lib/components/Mark.svelte';
	import { itemKey, type BuildItem } from '$lib/types';

	let { data } = $props();
	const live = getLive();
	const core = $derived(live.core!);
	const boards = $derived([...new Set(core.agents.flatMap((a) => a.labels.filter((l) => l.startsWith(data.boardPrefix)).map((l) => l.slice(data.boardPrefix.length))))].sort());
	/** The board test of the image's own run, else not tested. Never guessed from the commit alone. */
	const tested = (b: BuildItem) => {
		const t = core.tests.find((x) => x.build === itemKey(b.job, b.number, b.board) && x.suite === 'board');
		return t ? { t, state: t.state, text: t.state === 'running' ? `Being tested, ${t.verdict.replace(/^Board tests, /, '')}` : t.verdict } : { t: null, state: 'notreached', text: 'Not tested on a board' };
	};
</script>

<svelte:head><title>Images · Bench views</title></svelte:head>

<h1 class="title">Images</h1>
{#each boards as board (board)}
	{@const list = core.builds.filter((b) => b.board === board && b.image)}
	{@const soon = core.builds.find((b) => b.board === board && b.state === 'running' && !b.image)}
	<section>
		<h2 class="head" style="margin-bottom: 16px">{board}</h2>
		{#if !list.length}
			<div class="panel">
				<p class="title">No image yet</p>
				<p class="dim" style="margin-top: 8px">{#if soon}<a class="link" href={buildHref(soon.job, soon.number, soon.board)}>{soon.job} #{soon.number}</a> is building one now.{:else}No build Jenkins still holds archived one.{/if}</p>
				{#if soon?.progress != null}<div style="margin-top: 16px; max-width: 480px"><Bar p={soon.progress} /></div>{/if}
			</div>
		{:else}
			{@const [b, ...old] = list}
			{@const v = tested(b)}
			<div class="panel newest">
				<div>
					<p class="small faint">Newest, from <a class="link" href={buildHref(b.job, b.number, b.board)}>{b.job} #{b.number}</a>{#if b.startedAt}{" "}at {clock(b.startedAt)}{/if}</p>
					<p class="title" style="margin: 4px 0"><Mark state={v.state} /> {#if v.t}<a href={testHref(v.t.job, v.t.number, v.t.board, v.t.dir)}>{v.text}</a>{:else}{v.text}{/if}</p>
					<p class="dim cut"><span class="mono">{short(b.commit)}</span> {b.commitMessage ?? ''}</p>
					<p class="small faint mono" style="margin-top: 8px">{b.image!.name}</p>
				</div>
				<a class="btn" href="/download/{encodeURIComponent(b.job)}/{b.number}/{b.image!.path}" download>Download, {size(b.image!.size)}</a>
			</div>
			<div class="rows" style="margin-top: 8px">
				{#each old as o (`${o.job}${o.number}`)}
					{@const t = tested(o)}
					<div style="grid-template-columns: 16px 90px minmax(0, 1fr) minmax(0, 1.4fr) 80px auto">
						<Mark state={t.state} /><a class="link" href={buildHref(o.job, o.number, o.board)}>{o.job} #{o.number}</a><span>{t.text}</span>
						<span class="dim cut"><span class="mono">{short(o.commit)}</span> {o.commitMessage ?? ''}</span>
						<span class="nums dim">{size(o.image!.size)}</span>
						<a class="link" href="/download/{encodeURIComponent(o.job)}/{o.number}/{o.image!.path}" download>Download</a>
					</div>
				{/each}
			</div>
			<p class="small faint" style="margin-top: 12px">{plural(core.builds.filter((x) => x.board === board && !x.image).length, 'other build')} of this board archived no image, or Jenkins has dropped it.</p>
		{/if}
	</section>
{:else}
	<p class="empty">No board type is known yet.</p>
{/each}
