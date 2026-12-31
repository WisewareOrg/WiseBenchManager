<script lang="ts">
	import '../app.css';
	import Notices from '$lib/components/Notices.svelte';
	import Side from '$lib/components/Side.svelte';
	import { provideLive } from '$lib/live.svelte';

	let { data, children } = $props();
	// svelte-ignore state_referenced_locally
	const live = provideLive(data.snapshot);

	$effect(() => live.attach());
</script>

<a class="skip" href="#main">Skip to the page</a>
<div class="app" class:stale={live.old}>
	<Side />
	<main class="main" id="main">
		<Notices />
		{@render children()}
	</main>
</div>
<div class="sr-only" role="status" aria-live="polite">{live.announcement}</div>
