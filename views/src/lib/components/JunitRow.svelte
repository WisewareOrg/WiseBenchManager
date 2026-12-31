<script lang="ts">
	import { duration } from '$lib/format';
	import type { JunitCase, JunitCaseDetail } from '$lib/types';
	import State from './State.svelte';

	let { c, href }: { c: JunitCase; href: string } = $props();
	let detail = $state<JunitCaseDetail | null>(null);
	let requested = false;

	async function load(e: Event) {
		if (!(e.currentTarget as HTMLDetailsElement).open || requested) return;
		requested = true;
		try {
			const res = await fetch(href);
			if (res.ok) detail = await res.json();
			else requested = false;
		} catch {
			requested = false;
		}
	}
</script>

<tr>
	<td style="width: 1%"><State state={c.state} /></td>
	<td class="mono small" style="word-break: break-all">
		{#if c.more}
			<details open={c.state === 'failed'} ontoggle={load}>
				<summary>{c.name}</summary>
				{#if detail}
					{#if detail.detail}<pre class="log">{detail.detail}</pre>{/if}
					{#if detail.stdout}<pre class="log">{detail.stdout}</pre>{/if}
				{:else}<span class="faint small">loading…</span>{/if}
			</details>
		{:else}{c.name}{/if}
	</td>
	<td class="right small muted nowrap" style="width: 1%">{duration(c.durationMs)}</td>
</tr>
