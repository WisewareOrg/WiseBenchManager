<script lang="ts">
	let { data } = $props();
</script>

<svelte:head><title>Log · Bench views</title></svelte:head>

<p class="small"><button class="link" onclick={() => history.back()}>Back</button></p>
<h1 class="title">Raw log</h1>
<p class="dim">{data.scope}. {data.total.toLocaleString()} lines.{#if data.truncated} The last 4,000 are shown. <a class="link" href="?all=1{data.nodeQuery}">Show everything</a>.{/if} A snapshot: reload for newer output.</p>
<pre class="log">{data.text}</pre>
