<script lang="ts">
	import { testHref } from '$lib/format';
	import { dur } from '$lib/words';
	import type { TestItem } from '$lib/tests';
	import type { FailureSummary, TestRow } from '$lib/parse/pytest';
	import type { TestRunItem } from '$lib/types';
	import Mark from './Mark.svelte';

	let { t, summary, message, earlier, endpoint, run }: {
		t: { id: string; name: string | null; tag: string | null; ms?: number | null };
		summary: FailureSummary | null | undefined;
		message: string | null;
		earlier: TestRow['earlier'];
		endpoint: string;
		run: TestRunItem;
	} = $props();
	// A leading exception class name is dropped; the message itself is never reworded.
	const text = $derived.by(() => {
		const [kind, ...rest] = (message ?? '').split(': ');
		return rest.length && /^\w+(Error|Exception)$/.test(kind) ? rest.join(': ') : message;
	});
	let whole = $state<string[] | null>(null);
	async function load(e: Event) {
		if (!(e.currentTarget as HTMLDetailsElement).open || whole) return;
		const res = await fetch(`${endpoint}?id=${encodeURIComponent(t.id)}&after=0`).catch(() => null);
		if (res?.ok) whole = ((await res.json()) as { failure: string[] }).failure;
	}
</script>

<article class="panel fail-sheet" data-key="f{t.id}">
	<div>
		<div class="spread">
			<h2 class="head"><Mark state="failed" /> {t.name} {#if t.tag}<span class="tag">{t.tag}</span>{/if}</h2>
			<span class="dim nums">{t.ms && t.ms > 900 ? dur(t.ms) : ''}</span>
		</div>
		{#if summary?.doc}<p class="dim" style="margin-top: 4px">{summary.doc}</p>{/if}
	</div>
	<p style="font-size: 18px; line-height: 26px">{text ?? 'No message'}</p>
	{#if summary?.call}<div class="log"><b>{summary.call}</b>{#if summary.at}{'\n'}<span class="times">{summary.at}</span>{/if}</div>{/if}
	<p class="small dim">
		{#if earlier}{earlier.failed ? 'Also failed' : 'Passed'} in <a class="link" href={testHref(earlier.job, earlier.number, run.board, run.dir)}>{earlier.job} #{earlier.number}</a>.
		{:else}No earlier run of this board reached this test.{/if}
	</p>
	{#if summary && summary.lines > 0}
		<details ontoggle={load}>
			<summary>Whole failure, {summary.lines} lines</summary>
			{#if whole}<pre class="log">{whole.join('\n')}</pre>{:else}<p class="small faint">Loading…</p>{/if}
		</details>
	{/if}
</article>
