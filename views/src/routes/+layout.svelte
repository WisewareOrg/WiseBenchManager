<script lang="ts">
	import '../app.css';
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';

	let { data, children } = $props();

	// A page asks to be refreshed by returning refreshMs from its load; the timer is rebuilt when that changes.
	const refreshMs = $derived((page.data.refreshMs as number | undefined) ?? 0);
	let failed = $state(false);

	$effect(() => {
		if (!refreshMs) return;
		const id = setInterval(async () => {
			if (document.hidden) return;
			try {
				await invalidateAll();
				failed = false;
			} catch {
				failed = true;
			}
		}, refreshMs);
		return () => clearInterval(id);
	});

	const links = [
		['/', 'Now'],
		['/history', 'History'],
		['/images', 'Images'],
		['/caches', 'Caches']
	] as const;
	const here = (href: string) => (href === '/' ? page.url.pathname === '/' || page.url.pathname.startsWith('/runs') : page.url.pathname.startsWith(href));
</script>

<nav class="top">
	<span class="brand">Bench views</span>
	{#each links as [href, label] (href)}
		<a {href} aria-current={here(href) ? 'page' : undefined}>{label}</a>
	{/each}
	<span class="spacer"></span>
	{#if failed}<span class="chip failed">this app stopped answering</span>{/if}
	<span class="faint small">{refreshMs ? `refreshes every ${refreshMs / 1000}s` : 'static'} · read-only</span>
</nav>
<main>{@render children()}</main>
