<script lang="ts">
	import { clock, duration } from '$lib/format';
	import type { StepDetail, StepView } from '$lib/types';
	import Bitbake from './Bitbake.svelte';
	import Pytest from './Pytest.svelte';
	import State from './State.svelte';

	let { step, now, logHref, detailHref }: { step: StepView; now: number; logHref: string; detailHref: string } = $props();
	const live = $derived(step.state === 'running');
	const elapsed = $derived(step.startedAt ? (step.endedAt ?? (live ? now : step.startedAt)) - step.startedAt : null);
	const title = $derived(step.kind === 'bitbake' ? 'BitBake' : step.kind === 'pytest' ? 'Test suite' : step.tool === 'sh' ? 'Command' : step.tool);

	// The bulk text (test output, every warning) is fetched when a part that shows it is opened, and again while a running step grows.
	let detail = $state<StepDetail | null>(null);
	let wanted = $state(false);
	let loading = false;

	async function fetchDetail() {
		if (loading) return;
		loading = true;
		try {
			const res = await fetch(detailHref);
			if (res.ok) detail = (await res.json()) as StepDetail;
		} catch {
			/* the next update tries again */
		} finally {
			loading = false;
		}
	}

	function want() {
		wanted = true;
		if (!detail || (live && detail.lineCount !== step.lineCount)) void fetchDetail();
	}

	$effect(() => {
		const lines = step.lineCount;
		if (wanted && (!detail || detail.lineCount !== lines)) void fetchDetail();
	});
</script>

<details class="step" open={step.state === 'running' || step.state === 'failed'}>
	<summary>
		<State state={step.state} />
		<strong>{title}</strong>
		{#if step.command !== step.tool}<code class="small muted" style="word-break: break-all">{step.command}</code>{/if}
		<span class="small faint">{duration(elapsed)}{#if step.startedAt} · from {clock(step.startedAt)}{/if}</span>
	</summary>
	<div class="body">
		{#if step.bitbake}
			<Bitbake p={step.bitbake} full={detail?.bitbake} {now} {live} {want} />
		{:else if step.pytest}
			<Pytest run={step.pytest} full={detail?.pytest} {now} {want} />
		{:else if step.tail.length}
			<pre class="log">{step.tail.join('\n')}</pre>
		{:else}
			<p class="muted small">No output.</p>
		{/if}
		<p class="small" style="margin: 0.75rem 0 0"><a href={logHref}>Raw log for this step</a> <span class="faint">({step.lineCount.toLocaleString()} lines)</span></p>
	</div>
</details>
