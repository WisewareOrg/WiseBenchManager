<script lang="ts">
	import { page } from '$app/state';
	import { jobHref } from '$lib/format';

	let { data } = $props();
	const back = $derived(jobHref(page.params.job!, Number(page.params.number)));
</script>

<p class="small"><a href={back}>← Back to the run</a></p>
<h1>Raw log: {data.scope}</h1>
{#if data.failure}
	<p class="notice err" role="alert">{data.failure}.</p>
{:else}
	<p class="muted small">
		{data.total.toLocaleString()} lines.
		{#if data.truncated}Showing the last 4,000. <a href="?{new URLSearchParams({ ...Object.fromEntries(page.url.searchParams), all: '1' })}">Show everything</a>.{/if}
		This is a snapshot; reload for newer output.
	</p>
	<pre class="log tall">{data.text}</pre>
{/if}
