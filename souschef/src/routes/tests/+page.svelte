<!--
  @component Every test run Jenkins still holds, filtered by `?board=` and `?label=`, with the steps still to come.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import { buildHref, testHref } from '$lib/format';
  import { getLive } from '$lib/live.svelte';
  import { clock, dur, pct, plural, short } from '$lib/words';
  import Lead from '$lib/components/Lead.svelte';
  import Mark from '$lib/components/Mark.svelte';
  import { newestTests, testsLead } from '$lib/lead';

  const live = getLive();
  const core = $derived(live.core!);
  const boards = $derived([...new Set(core.tests.map((t) => t.board).filter((l): l is string => l !== null))].sort());
  const labels = $derived([...new Set(core.tests.map((t) => t.label))].sort());
  const board = $derived(page.url.searchParams.get('board'));
  const label = $derived(page.url.searchParams.get('label'));
  const list = $derived(core.tests.filter((b) => (!board || b.board === board) && (!label || b.label === label)));
  const link = (b: string | null, sv: string | null) =>
    `/tests?${[b ? `board=${encodeURIComponent(b)}` : '', sv ? `label=${encodeURIComponent(sv)}` : ''].filter(Boolean).join('&')}`;
  const matches = (t: (typeof core.tests)[number]): boolean =>
    (!board || t.board === board) && (!label || t.label === label);
  const lead = $derived(testsLead(core, matches));
  const nowBad = $derived(newestTests(core).filter((t) => t.state === 'failed' && matches(t)));
  const coming = $derived(
    core.coming.filter((c) => c.kind === 'test' && (!board || c.board === board) && (!label || c.label === label)),
  );
  const max = $derived(
    Math.max(1, ...core.tests.map((b) => b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))),
  );
  const day = (t: number) =>
    new Date(t).toDateString() === new Date(live.now).toDateString()
      ? ''
      : `${new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, `;
</script>

<svelte:head><title>Tests · Souschef</title></svelte:head>

<div class="spread">
  <h1 class="title">Tests</h1>
  <div style="display: flex; gap: 12px; flex-wrap: wrap">
    <div class="filter" role="group" aria-label="Board">
      <a href={resolve(link(null, label))} aria-current={board ? undefined : 'true'}>All boards</a>
      {#each boards as b (b)}<a href={resolve(link(b, label))} aria-current={board === b ? 'true' : undefined}>
          {b}
        </a>{/each}
    </div>
    <div class="filter" role="group" aria-label="Which tests">
      <a href={resolve(link(board, null))} aria-current={label ? undefined : 'true'}>All tests</a>
      {#each labels as l (l)}<a href={resolve(link(board, l))} aria-current={label === l ? 'true' : undefined}>
          {l}
        </a>{/each}
    </div>
  </div>
</div>
<Lead {lead} />
<section>
  {#if list.length}
    <div class="rows">
      {#each coming as c (`${c.job}${String(c.number)}${c.board}${c.step}`)}
        <a class="run-row" href={resolve(buildHref(c.job, c.number, c.board))}>
          <Mark state="notreached" />
          <span>
            <b>{c.job} #{c.number}</b><span class="small faint" style="display: block">{c.label}, to come</span>
          </span>
          <span class="dim">{c.reason}<span class="small faint" style="display: block">{c.board}</span></span>
          <span class="why"></span><span></span><span></span>
        </a>
      {/each}
      {#each list as b (`${b.job}${String(b.number)}${b.board ?? ''}${b.dir}`)}
        {const ms = $derived(b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))}
        <a
          class={['run-row', nowBad.includes(b) && 'now-bad']}
          href={resolve(testHref(b.job, b.number, b.board, b.dir))}
          data-sveltekit-preload-data="hover"
        >
          <Mark state={b.state} />
          <span>
            <b>{b.job} #{b.number}</b><span class="small faint" style="display: block">
              {b.label}, {b.startedAt ? day(b.startedAt) + clock(b.startedAt) : ''}
            </span>
          </span>
          <span>
            <span class={b.state === 'failed' ? 't-failed' : b.state === 'running' ? 't-running' : ''}>
              {b.verdict}
            </span>
            <span class="small faint" style="display: block">{b.board ?? 'board type unknown'}</span>
          </span>
          <span class="why dim cut" title={b.commitMessage ?? ''}>
            {b.commitMessage ?? ''}<span class="mono small faint" style="display: block">{short(b.commit)}</span>
          </span>
          <div class="track" title="{b.state}, {dur(ms)}"><i class={b.state} style="width: {pct(ms, max)}%"></i></div>
          <span class="nums">{dur(ms)}</span>
        </a>
      {/each}
    </div>
    <p class="small faint" style="margin-top: 16px">
      {plural(list.length, 'test run')}, every test run of the runs Jenkins still holds. Bars share one time scale.
    </p>
  {:else}
    <p class="empty">{core.jenkins.ok ? 'Jenkins holds no test runs yet.' : 'No test runs have been read yet.'}</p>
  {/if}
</section>
