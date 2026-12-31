<script lang="ts">
	import { ago } from '$lib/format';
	import type { Source } from '$lib/types';

	let { source, now, what }: { source: Source<unknown>; now: number; what: string } = $props();
</script>

{#if !source.ok}
	<p class="notice err" role="alert">
		{source.error}.
		{#if source.stale}
			Showing the last {what} received {ago(source.stale.at, now)}.
		{:else}
			No {what} received yet.
		{/if}
	</p>
{/if}
