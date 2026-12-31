<script lang="ts">
	import { clock, duration } from '$lib/format';
	import type { StepView } from '$lib/types';
	import Bitbake from './Bitbake.svelte';
	import Pytest from './Pytest.svelte';
	import State from './State.svelte';

	let { step, now, logHref }: { step: StepView; now: number; logHref: string } = $props();
	const live = $derived(step.state === 'running');
	const elapsed = $derived(step.startedAt ? (step.endedAt ?? (live ? now : step.startedAt)) - step.startedAt : null);
	const title = $derived(step.kind === 'bitbake' ? 'BitBake' : step.kind === 'pytest' ? 'Test suite' : step.tool === 'sh' ? 'Command' : step.tool);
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
			<Bitbake p={step.bitbake} {now} {live} />
		{:else if step.pytest}
			<Pytest run={step.pytest} {now} />
		{:else if step.tail.length}
			<pre class="log">{step.tail.join('\n')}</pre>
		{:else}
			<p class="muted small">No output.</p>
		{/if}
		<p class="small" style="margin: 0.75rem 0 0"><a href={logHref}>Raw log for this step</a> <span class="faint">({step.lineCount.toLocaleString()} lines)</span></p>
	</div>
</details>
