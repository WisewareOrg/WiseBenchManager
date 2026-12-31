<!-- @component One failed test: its reason, its call, the earlier run that reached it and the whole failure. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { testHref } from '#lib/format';
  import { dur } from '#lib/words';
  import type { FailureSummary, TestRow } from '#lib/parse/pytest';
  import type { TestRunItem } from '#lib/types';
  import Mark from './Mark.svelte';

  const {
    t,
    summary,
    message,
    earlier,
    endpoint,
    run,
    pending = false,
  }: {
    t: { id: string; name: string | null; tag: string | null; ms?: number | null };
    summary: FailureSummary | null | undefined;
    message: string | null;
    earlier: TestRow['earlier'];
    endpoint: string;
    run: TestRunItem;
    /** The suite is still running, so pytest has not yet printed why this test failed. */
    pending?: boolean;
  } = $props();
  // The whole exception class name (dots included) is dropped, the message itself is never reworded, and at most
  // four lines show.
  const text = $derived.by(() => {
    const m = /^[\w.]+(?:Error|Exception|Exit|Failed|Timeout)\b:? ?/.exec(message ?? '');
    const body = m ? (message ?? '').slice(m[0].length) : message;
    return body ? body.split('\n').slice(0, 4).join('\n') : body;
  });
  /** A line break that survives Svelte's whitespace collapsing. */
  const BREAK = '\n';
  let whole = $state<string[] | null>(null);
  async function load(e: Event) {
    if (!(e.currentTarget as HTMLDetailsElement).open || whole) return;
    const res = await globalThis.fetch(`${endpoint}?id=${encodeURIComponent(t.id)}&after=0`).catch(() => null);
    if (res?.ok) whole = ((await res.json()) as { failure: string[] }).failure;
  }
</script>

<article class="panel fail-sheet" data-key="f{t.id}">
  <div>
    <div class="spread">
      <h2 class="head">
        <Mark state="failed" />
        {t.name}
        {#if t.tag}<span class="tag">{t.tag}</span>{/if}
      </h2>
      <span class="dim nums">{t.ms && t.ms > 900 ? dur(t.ms) : ''}</span>
    </div>
    {#if summary?.doc}<p class="dim" style="margin-top: 4px">{summary.doc}</p>{/if}
  </div>
  {#if pending && !message}
    <p class="dim" style="font-size: 16px; line-height: 24px">
      pytest reports the reason when the suite ends. <a
        class="link"
        href={resolve(testHref(run.job, run.number, run.board, run.dir, t.id))}
      >
        See what the test printed
      </a>.
    </p>
  {:else}
    <p
      style="font-size: 16px; line-height: 24px; white-space: pre-line; display: -webkit-box;
        -webkit-line-clamp: 4; -webkit-box-orient: vertical; overflow: hidden"
    >
      {text ?? 'No message'}
    </p>
  {/if}
  {#if summary?.call}<div class="log">
      <b>{summary.call}</b>{#if summary.at}{BREAK}<span class="times">{summary.at}</span>{/if}
    </div>{/if}
  <p class="small dim">
    {#if earlier}{earlier.failed ? 'Also failed' : 'Passed'} in
      <a class="link" href={resolve(testHref(earlier.job, earlier.number, run.board, run.dir))}>
        {earlier.job} #{earlier.number}
      </a>.
    {:else}No earlier run of this target reached this test.{/if}
  </p>
  {#if summary && summary.lines > 0}
    <details ontoggle={load}>
      <summary>Whole failure, {summary.lines} lines</summary>
      {#if whole}<pre class="log">{whole.join('\n')}</pre>{:else}<p class="small faint">Loading…</p>{/if}
    </details>
  {/if}
</article>
