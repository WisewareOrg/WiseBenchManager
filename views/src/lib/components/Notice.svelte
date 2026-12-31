<script lang="ts">
	import { ago } from '$lib/format';
	import type { Health } from '$lib/types';

	let { health, now, what }: { health: Health; now: number; what: string } = $props();
</script>

{#if !health.ok}
	<p class="notice err" role="alert">
		{health.error ?? 'The source is not answering'}.
		{#if health.at}
			Showing the last {what} received {ago(health.at, now)}.
		{:else}
			No {what} received yet.
		{/if}
	</p>
{/if}
