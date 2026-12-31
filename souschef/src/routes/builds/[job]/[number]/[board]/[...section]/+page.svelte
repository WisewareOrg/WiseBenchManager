<!--
  @component One build: how far BitBake has got while the run goes, and the sections of the record the run archived
  once it is over.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import { compiledCount, timeline } from '#lib/buildview';
  import { buildHref, testHref } from '#lib/format';
  import { overviewLead } from '#lib/lead';
  import { getLive } from '#lib/live.svelte';
  import { clock, dur, short, size, stepName } from '#lib/words';
  import { downloadHref, logHref } from '#lib/components/links';
  import type { BuildPage } from '#lib/types';
  import { ask, recordUrl, type RecordState } from '#lib/records';
  import BakeView from '#lib/components/BakeView.svelte';
  import ImageSection from '#lib/components/build/ImageSection.svelte';
  import Mark from '#lib/components/Mark.svelte';
  import Overview from '#lib/components/build/Overview.svelte';
  import Recipes from '#lib/components/build/Recipes.svelte';
  import Setup from '#lib/components/build/Setup.svelte';
  import Time from '#lib/components/build/Time.svelte';
  import type { load } from './+page';

  const { data }: { data: Awaited<ReturnType<typeof load>> } = $props();
  const live = getLive();
  $effect(() => live.use(data.topic));
  const p = $derived((live.pages[data.topic] ?? data.page) as BuildPage | null);

  // What the build left. It is asked for again until the server has read it.
  let found = $state<{ key: string; state: RecordState } | null>(null);
  const key = $derived(
    p ? `${p.build.job}#${String(p.build.number)}:${p.build.board ?? ''}:${String(p.build.runRunning)}` : '',
  );
  $effect(() => {
    const k = key;
    if (!p || !k) return;
    const url = recordUrl(p.build.job, p.build.number, p.build.board);
    let timer: ReturnType<typeof globalThis.setTimeout> | undefined;
    let alive = true;
    const read = async () => {
      const state = (await ask<RecordState>(url)) ?? { status: 'error', message: 'The record could not be fetched' };
      if (!alive) return;
      found = { key: k, state };
      if (state.status !== 'ready') timer = globalThis.setTimeout(() => void read(), 5000);
    };
    void read();
    return () => {
      alive = false;
      globalThis.clearTimeout(timer);
    };
  });
  const got = $derived(found?.key === key ? found.state : null);
  const running = $derived(p?.build.state === 'running');
  const base = $derived(p ? buildHref(p.build.job, p.build.number, p.build.board) : '');
  const { section: sectionPath = '' } = $derived(page.params);
  const section = $derived(sectionPath.split('/'));
  const sections = [
    ['', 'Overview'],
    ['time', 'Time'],
    ['recipes', 'Recipes'],
    ['image', 'Image'],
    ['setup', 'Setup'],
  ] as const;
</script>

<svelte:head><title>{p ? `${p.build.job} #${String(p.build.number)} build` : 'Build'} · Souschef</title></svelte:head>

{#if !p}
  <h1 class="title">This build is not here</h1>
  <p class="dim">
    Jenkins no longer holds it. <a class="link" href={resolve('/builds', {})}>See the builds it does hold</a>.
  </p>
{:else}
  {const b = $derived(p.build)}
  <header class="run-head">
    <h1 class="title">
      <Mark state={b.state} /> Build of {b.job} #{b.number}
      <span class="dim" style="font-weight: 400">for {b.board ?? 'a target that is not known'}</span>
    </h1>
    <div style="display: flex; flex-wrap: wrap; gap: 8px; align-items: start">
      {#if b.image}<a
          class="btn quiet"
          href={resolve(downloadHref(b.job, b.number, b.image.path))}
          download
          title={b.image.name}
        >
          Download image, {size(b.image.size)}
        </a>{/if}
      {#if p.steps[0]}<a class="btn quiet" href={resolve(logHref(b.job, b.number, p.steps[0].id))}> Log </a>{/if}
      {#if p.jenkinsLink}<a class="btn quiet" href={p.jenkinsLink}>Open in Jenkins</a>{/if}
    </div>
    <div class="facts" style="grid-column: 1 / -1">
      <span title={b.commitMessage ?? ''}><span class="mono">{short(b.commit)}</span> {b.commitMessage ?? ''}</span>
      {#if b.startedAt}<span>
          Started {clock(b.startedAt)}, {b.durationMs
            ? `took ${dur(b.durationMs)}`
            : `${dur(live.now - b.startedAt)} so far`}
        </span>{/if}
      {#if b.waitedMs}<span>Waited {dur(b.waitedMs)} for the machine</span>{/if}
      {#if b.cache?.push}<span>{b.cache.push.uploaded} objects added to bakery</span>{/if}
      <span class="chips">
        Tests of this image:
        {#each p.tests as t (t.dir)}<a class="chip-link" href={resolve(testHref(t.job, t.number, t.board, t.dir))}>
            <Mark state={t.state} />
            {t.label}
          </a>{/each}
        {#each p.coming as c (c.step)}<span class="chip-link dashed" title={c.reason}>
            <Mark state="notreached" />
            {c.label}, {c.holder.text}
          </span>{/each}
        {#if !p.tests.length && !p.coming.length}<span class="faint">
            {p.build.state === 'passed' ? 'Not tested' : 'none yet'}
          </span>{/if}
      </span>
    </div>
  </header>

  {#if running}
    {#each p.steps.filter((x) => x.bitbake) as step (step.id)}
      <h2 class="head" style="margin-top: 32px">{stepName(step.command)} <Mark state={step.state} /></h2>
      <BakeView {step} now={live.now} />
      <p class="small">
        <a class="link" href={resolve(logHref(b.job, b.number, step.id))}>Raw log of this call</a>
      </p>
    {:else}
      <section class="panel"><p class="head">{b.verdict}</p></section>
    {/each}
  {:else if got?.status === 'ready'}
    {const record = $derived(got.record)}
    <nav class="sections" aria-label="Sections of this build">
      {#each sections as [slug, label] (slug)}<a
          href={resolve(`${base}${slug ? `/${slug}` : ''}`)}
          aria-current={section[0] === slug ? 'page' : undefined}
        >
          {label}
        </a>{/each}
    </nav>
    {#if section[0] === 'time'}<Time {record} {base} />
    {:else if section[0] === 'recipes'}<Recipes {record} open={section[1] ? decodeURIComponent(section[1]) : null} />
    {:else if section[0] === 'image'}<ImageSection
        {got}
        job={b.job}
        {base}
        open={section[1] ? decodeURIComponent(section[1]) : null}
      />
    {:else if section[0] === 'setup'}<Setup {got} />
    {:else}<Overview
        {got}
        job={b.job}
        {base}
        lead={overviewLead(b, p.tests, {
          compiled: compiledCount(record),
          earlierCompiled: got.earlierCompiled,
          inBitbake: dur(timeline(record).length) || '0 s',
        })}
      />{/if}
  {:else}
    {#if !got}
      <p class="empty">Reading what the build left…</p>
    {:else if got.status === 'pending'}
      <p class="notice" style="background: var(--raised)">
        Reading what the build left. This page fills in when it is done.
      </p>
    {:else if got.status === 'error'}
      <p class="notice bad">{got.message}.</p>
    {:else}
      <p class="notice" style="background: var(--raised)">
        BitBake left nothing to read for this build. What the console says is below.
      </p>
    {/if}
    {#each p.steps.filter((x) => x.bitbake) as step, i (step.id)}
      <h2 class="head" style="margin-top: 32px">{stepName(step.command)} <Mark state={step.state} /></h2>
      <BakeView {step} now={live.now} issues={i === 0} />
      <p class="small">
        <a class="link" href={resolve(logHref(b.job, b.number, step.id))}>Raw log of this call</a>
      </p>
    {:else}
      <section class="panel">
        <p class="head">{b.stoppedAt ?? b.verdict}</p>
        <p class="dim" style="margin-top: 8px">BitBake did not start in this build.</p>
      </section>
    {/each}
  {/if}
{/if}
