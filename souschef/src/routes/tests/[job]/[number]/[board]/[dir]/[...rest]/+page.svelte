<!--
  @component One test run: how far it is, the tests that failed and why, the live output, and every test of the run.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { SvelteMap } from 'svelte/reactivity';
  import { buildHref, testHref } from '$lib/format';
  import { getLive } from '$lib/live.svelte';
  import { count, listTests, totalOf, unnamedFailures } from '$lib/tests';
  import { clock, dur, short, size } from '$lib/words';
  import FailSheet from '$lib/components/FailSheet.svelte';
  import Lead from '$lib/components/Lead.svelte';
  import Mark from '$lib/components/Mark.svelte';
  import { testRunLead } from '$lib/lead';
  import Tape from '$lib/components/Tape.svelte';
  import TestOutput from '$lib/components/TestOutput.svelte';
  import { downloadHref, logHref } from '$lib/components/links';
  import type { TestPage } from '$lib/types';
  import type { load } from './+page.server';

  const { data }: { data: Awaited<ReturnType<typeof load>> } = $props();
  const live = getLive();
  $effect(() => live.use(data.topic));
  const p = $derived((live.pages[data.topic] ?? data.page) as TestPage | null);
  const r = $derived(p?.run);
  const lead = $derived(r ? testRunLead(r) : null);
  const step = $derived(p?.step ?? null);
  const list = $derived(step ? listTests(step, live.now) : []);
  const named = $derived((list.at(0)?.name ?? null) !== null);
  const running = $derived(r?.state === 'running');
  const total = $derived(step ? totalOf(step, list) : null);
  const done = $derived(list.filter((t) => t.state !== 'running').length);
  const kind = $derived(r ? r.label.toLowerCase().replace(/ tests?$/, '') : '');
  const failed = $derived(named ? list.filter((t) => t.state === 'failed') : []);
  const unnamed = $derived(step && !named ? unnamedFailures(step) : []);
  const current = $derived(list.find((t) => t.state === 'running'));
  const shown = $derived(list.find((t) => t.id === data.selected) ?? (running ? (current ?? list.at(-1)) : null));
  const endpoint = $derived(
    r
      ? `/api/tests/${encodeURIComponent(r.job)}/${String(r.number)}/${encodeURIComponent(r.board ?? 'unknown')}/${encodeURIComponent(r.dir)}`
      : '',
  );
  const groups = $derived.by(() => {
    const g = new SvelteMap<string, typeof list>();
    for (const t of list) g.set(t.suite, [...(g.get(t.suite) ?? []), t]);
    return [...g];
  });
  const where = $derived(
    !r
      ? ''
      : r.state === 'running'
        ? r.agent
          ? `running on ${r.agent}`
          : 'getting ready'
        : r.state === 'failed'
          ? (r.stoppedAt ?? (r.agent ? `failed on ${r.agent}` : 'failed'))
          : r.state,
  );
  const sheets = $derived(named ? failed.map((t) => ({ t, row: t.row! })) : []);

  $effect(() => {
    if (data.selected) {
      globalThis.document
        .querySelector(`[data-key="f${CSS.escape(data.selected)}"]`)
        ?.scrollIntoView({ block: 'start' });
    }
  });
</script>

<svelte:head><title>{r ? `${r.job} #${String(r.number)} ${r.label}` : 'Test run'} · Souschef</title></svelte:head>

{#if !p || !r}
  <div>
    <h1 class="title">This test run is not here</h1>
    <p class="dim">
      Jenkins no longer holds it. <a class="link" href={resolve('/tests', {})}>See the test runs it does hold</a>.
    </p>
  </div>
{:else}
  <header class="run-head">
    <h1 class="title">
      <Mark state={r.state} />
      {r.job} #{r.number} <span class="dim" style="font-weight: 400">{r.label}, {where}</span>
    </h1>
    <div style="display: flex; flex-wrap: wrap; gap: 8px; align-items: start">
      {#if p.build?.image}<a
          class="btn quiet"
          href={resolve(downloadHref(r.job, r.number, p.build.image.path))}
          download
          title={p.build.image.name}
        >
          Download image, {size(p.build.image.size)}
        </a>{/if}
      {#if r.stepId !== null}<a class="btn quiet" href={resolve(logHref(r.job, r.number, r.stepId))}> Raw log </a>{/if}
      {#if p.jenkinsLink}<a class="btn quiet" href={p.jenkinsLink}>Open in Jenkins</a>{/if}
    </div>
    <div class="facts" style="grid-column: 1 / -1">
      <span>{r.board ?? 'board type unknown'}</span>
      <span title={r.commitMessage ?? ''}><span class="mono">{short(r.commit)}</span> {r.commitMessage ?? ''}</span>
      {#if r.startedAt}<span>
          Started {clock(r.startedAt)}, {r.durationMs
            ? `took ${dur(r.durationMs)}`
            : `${dur(live.now - r.startedAt)} so far`}
        </span>{/if}
      <span>
        From {r.job} #{r.number}:
        {#if p.build}<a href={resolve(buildHref(p.build.job, p.build.number, p.build.board))}>its build</a>{:else}<span
            class="faint"
          >
            the build of this image is not known
          </span>{/if}{#each p.others as o (`${o.kind}${o.board ?? ''}${o.dir ?? ''}`)}, <a
            href={resolve(
              o.kind === 'build' ? buildHref(r.job, r.number, o.board) : testHref(r.job, r.number, o.board, o.dir!),
            )}
          >
            {o.label.toLowerCase()} for {o.board ?? 'unknown'}
          </a>{/each}
      </span>
    </div>
  </header>

  {#if lead}<Lead {lead} />{/if}

  <div class="detail test-run">
    {#if !step}
      <section class="panel">
        <p class="head">{r.stoppedAt ?? r.verdict}</p>
        <p class="dim" style="margin-top: 8px">
          {r.stoppedAt
            ? 'The board stage stopped before pytest started, so there are no tests to show.'
            : 'The board is being prepared. The tests have not started.'}
        </p>
      </section>
    {:else}
      <section class="panel">
        <div class="spread" style="margin-bottom: 20px">
          <p class={['display', running ? 'n-live' : failed.length || unnamed.length ? 'as-head' : 'n-ok']}>
            {#if running}{#if total}{done} <span class="faint">of {total} {kind} tests</span>{:else}{done}
                <span class="faint">{kind} tests done</span>{/if}
            {:else if failed.length || unnamed.length}Every test, in order
            {:else}{count(list, 'passed')} <span class="faint">{kind} tests passed</span>{/if}
          </p>
          <span class="small dim nums">{dur((step.endedAt ?? live.now) - (step.startedAt ?? live.now))}</span>
        </div>
        <Tape {list} total={running ? total : null} run={r} selected={shown?.id ?? null} ms={list.some((t) => t.ms)} />
        {#if step.pytest?.deselected}<p class="small faint" style="margin-top: 8px">
            {step.pytest.deselected} more were deselected for this board.
          </p>{/if}
        {#if running && step.lastAt && live.now - step.lastAt > 180000}<p class="small dim" style="margin-top: 8px">
            Last output {clock(step.lastAt)}
          </p>{/if}
      </section>

      {#each sheets as { t, row } (t.id)}
        <FailSheet
          t={{ id: t.id, name: t.name, tag: t.tag, ms: t.ms }}
          summary={row.summary}
          message={row.message}
          earlier={row.earlier}
          {endpoint}
          run={r}
          pending={running}
        />
      {/each}
      {#each unnamed as u (u.id)}
        <FailSheet
          t={{ id: u.id, name: u.name, tag: u.tag }}
          summary={u.summary}
          message={u.message}
          earlier={null}
          {endpoint}
          run={r}
        />
      {/each}

      {#if running}
        <div class="live-split">
          <section class="panel" style="padding: 16px">
            {#each [...list].reverse() as t (`${t.id}${String(t.t0 ?? '')}`)}
              <a
                class="test"
                href={resolve(testHref(r.job, r.number, r.board, r.dir, t.id))}
                title={t.id}
                aria-current={shown?.id === t.id ? 'true' : undefined}
              >
                <Mark state={t.state} /><span class={t.state === 'skipped' ? 'faint' : ''}>{t.name ?? t.suite}</span>
                <span>
                  {#if t.tag}<span class="tag">{t.tag}</span>{/if}
                </span><span class="nums small dim">{t.ms && t.ms > 900 ? dur(t.ms) : ''}</span>
              </a>
            {:else}<p class="empty">Collecting tests…</p>{/each}
          </section>
          {#if shown}
            <section class="panel">
              <div class="spread">
                <h2 class="head">
                  <Mark state={shown.state} />
                  {shown.name}
                  {#if shown.tag}<span class="tag">{shown.tag}</span>{/if}
                </h2>
                <span class="nums {shown.state === 'running' ? 't-running' : 'dim'}">
                  {shown.ms && shown.ms > 900 ? dur(shown.ms) : ''}
                </span>
              </div>
              <p class="small faint" style="margin: 2px 0 12px">
                {shown.state === 'running' ? 'On the board now' : `Finished`}{#if current && shown !== current}. <a
                    class="link"
                    href={resolve(testHref(r.job, r.number, r.board, r.dir))}
                  >
                    Back to the running test
                  </a>{/if}
              </p>
              <TestOutput {endpoint} id={shown.id} running={shown.state === 'running'} tick={step.lineCount} />
            </section>
          {/if}
        </div>
      {:else}
        {#if shown && shown.state !== 'failed'}
          <section class="panel">
            <div class="spread">
              <h2 class="head">
                <Mark state={shown.state} />
                {shown.name}
                {#if shown.tag}<span class="tag">{shown.tag}</span>{/if}
              </h2>
              <span class="nums dim">{dur(shown.ms)}</span>
            </div>
            <div style="margin-top: 12px"><TestOutput {endpoint} id={shown.id} running={false} tick={0} /></div>
          </section>
        {/if}
        <section class="panel">
          <h2 class="head" style="margin-bottom: 12px">All {list.length} tests</h2>
          {#if named}
            {#each groups as [suite, tests] (suite)}
              <div class="suite">
                <h3>{suite}</h3>
                {#each tests as t (t.id)}
                  <a
                    class="test"
                    href={resolve(testHref(r.job, r.number, r.board, r.dir, t.id))}
                    title={t.id}
                    aria-current={shown?.id === t.id ? 'true' : undefined}
                  >
                    <Mark state={t.state} /><span class={t.state === 'skipped' ? 'faint' : ''}>{t.name}</span>
                    <span>
                      {#if t.tag}<span class="tag">{t.tag}</span>{/if}
                    </span><span class="nums small dim">{t.ms && t.ms > 900 ? dur(t.ms) : ''}</span>
                  </a>
                {/each}
              </div>
            {/each}
          {:else}
            <p class="empty">This run printed no test names, only results per file.</p>
            {#each groups as [suite, tests] (suite)}
              <div class="test" style="grid-template-columns: minmax(0, 1fr) auto">
                <span>{suite}</span><span style="display: flex; gap: 4px">
                  {#each tests as t, i (i)}<Mark state={t.state} />{/each}
                </span>
              </div>
            {/each}
          {/if}
        </section>
      {/if}
    {/if}
  </div>
{/if}
