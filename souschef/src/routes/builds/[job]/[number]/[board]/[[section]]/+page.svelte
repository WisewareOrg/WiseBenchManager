<script lang="ts">
	import { getLive } from '$lib/live.svelte';
	import { testHref } from '$lib/format';
	import { clock, dur, plural, short, size } from '$lib/words';
	import type { BuildPage } from '$lib/types';
	import BakeView from '$lib/components/BakeView.svelte';
	import Mark from '$lib/components/Mark.svelte';

	let { data } = $props();
	const live = getLive();
	$effect(() => live.use(data.topic));
	const p = $derived((live.pages[data.topic] ?? data.page) as BuildPage | null);
</script>

{#if !p}
	<h1 class="title">This build is not here</h1>
	<p class="dim">Jenkins no longer holds it. <a class="link" href="/builds">See the builds it does hold</a>.</p>
{:else}
	{@const b = p.build}
	<header class="run-head">
		<h1 class="title"><Mark state={b.state} /> {b.job} #{b.number} <span class="dim" style="font-weight: 400">Build, {b.verdict.toLowerCase()}</span></h1>
		<div class="facts" style="grid-column: 1 / -1">
			<span>{b.board ?? 'board type unknown'}</span>
			<span><span class="mono">{short(b.commit)}</span> {b.commitMessage ?? ''}</span>
			<span class="chips">
				Tests of this image:
				{#each p.tests as t (t.dir)}<a class="chip-link" href={testHref(t.job, t.number, t.board, t.dir)}><Mark state={t.state} /> {t.suite === 'board' ? 'Board tests' : 'Host tests'}</a>{/each}
				{#each p.coming as c (c.part)}<span class="chip-link dashed" title={c.reason}><Mark state="notreached" /> {c.part === 'board' ? 'Board tests' : 'Host tests'}, {c.holder.text}</span>{/each}
				{#if !p.tests.length && !p.coming.length}<span class="faint">none yet</span>{/if}
			</span>
			{#if b.startedAt}<span>Started {clock(b.startedAt)}, {b.durationMs ? `took ${dur(b.durationMs)}` : `${dur(live.now - b.startedAt)} so far`}</span>{/if}
		</div>
	</header>
	{#each p.steps.filter((x) => x.bitbake) as step (step.id)}
		<h2 class="head" style="margin-top: 32px">{step.command.replace(/^mise exec -- (uv run --locked )?/, '')} <Mark state={step.state} /></h2>
		<BakeView {step} now={live.now} />
		<p class="small"><a class="link" href="/runs/{encodeURIComponent(b.job)}/{b.number}/log?node={step.id}">Raw log of this call</a> <span class="faint">{plural(step.lineCount, 'line')}</span></p>
	{:else}
		<section class="panel"><p class="head">{b.stoppedAt ?? b.verdict}</p><p class="dim" style="margin-top: 8px">BitBake did not start in this build.</p></section>
	{/each}
	<section class="panel" style="margin-top: 16px">
		<p class="dim">Time, recipes, image contents and setup need BitBake's own event log from the builder, which this service does not read yet.</p>
		<ul class="dim" style="margin-top: 8px">
			{#each p.tests as t (t.dir)}<li><a class="link" href={testHref(t.job, t.number, t.board, t.dir)}>{t.suite === 'board' ? 'Board tests' : 'Host tests'}</a>, {t.verdict}</li>{/each}
			{#if b.image}<li><a class="link" href="/download/{encodeURIComponent(b.job)}/{b.number}/{b.image.path}" download>Download image, {size(b.image.size)}</a></li>{/if}
			{#if p.jenkinsLink}<li><a class="link" href={p.jenkinsLink}>Open in Jenkins</a></li>{/if}
		</ul>
	</section>
{/if}
