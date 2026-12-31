<script lang="ts">
	import '../app.css';
	import { page } from '$app/state';
	import { provideLive } from '$lib/live.svelte';

	let { data, children } = $props();
	// svelte-ignore state_referenced_locally
	const live = provideLive(data.snapshot);

	$effect(() => live.attach());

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
		<a {href} aria-current={here(href) ? 'page' : undefined} data-sveltekit-preload-data="hover">{label}</a>
	{/each}
	<span class="spacer"></span>
	{#if !live.connected}<span class="chip failed">live updates lost, reconnecting</span>{/if}
	<span class="faint small">live · read-only</span>
</nav>
<main>{@render children()}</main>
