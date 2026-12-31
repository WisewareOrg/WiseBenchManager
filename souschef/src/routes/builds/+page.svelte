<!-- @component Every build Jenkins still holds, filtered to one target when `?board=` names it. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import { buildHref } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import { clock, dur, pct, plural, short, size } from '#lib/words';
  import type { BuildItem } from '#lib/boundary';
  import { sameRun } from '#lib/tests';
  import Lead from '#lib/components/Lead.svelte';
  import Mark from '#lib/components/Mark.svelte';
  import { buildsLead, newestBuilds } from '#lib/lead';

  const live = getLive();
  const core = $derived(live.core!);
  const boards = $derived([...new Set(core.builds.map((b) => b.board).filter((l): l is string => l !== null))].sort());
  const board = $derived(page.url.searchParams.get('board'));
  const list = $derived(core.builds.filter((b) => !board || b.board === board));
  /** The test runs of a build's image, as the marks beside it. */
  const tests = (b: BuildItem) => core.tests.filter((t) => sameRun(t, b));
  const lead = $derived(buildsLead(core, board));
  const nowBad = $derived(newestBuilds(core).filter((b) => b.state === 'failed'));
  const max = $derived(
    Math.max(1, ...core.builds.map((b) => b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))),
  );
  const day = (t: number) =>
    new Date(t).toDateString() === new Date(live.now).toDateString()
      ? ''
      : `${new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })}, `;
</script>

<svelte:head><title>Builds · Souschef</title></svelte:head>

<div class="spread">
  <h1 class="title">Builds</h1>
  <div class="filter" role="group" aria-label="Target">
    <a href={resolve('/builds', {})} aria-current={board ? undefined : 'true'}>All targets</a>
    {#each boards as b (b)}<a
        href={resolve(`/builds?board=${encodeURIComponent(b)}`, {})}
        aria-current={board === b ? 'true' : undefined}
      >
        {b}
      </a>{/each}
  </div>
</div>
<Lead {lead} />
<section>
  {#if list.length}
    <div class="rows">
      <div class="build-row row-head small faint">
        <span></span><span>Build</span><span>Outcome</span><span class="why">Commit</span><span>Time taken</span><span>
          Image
        </span><span>Tested</span>
      </div>
      {#each list as b (`${b.job}${String(b.number)}${b.board ?? ''}`)}
        {const ms = $derived(b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))}
        <a
          class={['build-row', nowBad.includes(b) && 'now-bad']}
          href={resolve(buildHref(b.job, b.number, b.page))}
          data-sveltekit-preload-data="hover"
        >
          <Mark state={b.state} />
          <span>
            <b>{b.job} #{b.number}</b><span class="small faint" style="display: block">
              {b.startedAt ? day(b.startedAt) + clock(b.startedAt) : ''}
            </span>
          </span>
          <span>
            <span class={b.state === 'failed' ? 't-failed' : b.state === 'running' ? 't-running' : ''}>
              {b.verdict}
            </span>
            <span class="small faint" style="display: block">{b.board ?? 'target unknown'}</span>
          </span>
          <span class="why dim cut" title={b.commitMessage ?? ''}>
            {b.commitMessage ?? ''}<span class="mono small faint" style="display: block">{short(b.commit)}</span>
          </span>
          <span>
            <span class="small nums">{dur(ms)}</span>
            <span class="track" title="{b.state}, {dur(ms)}">
              <i class="amount" style="width: {pct(ms, max)}%"></i>
            </span>
          </span>
          <span class="small dim nums">{b.image ? size(b.image.size) : ''}</span>
          <span class="tested">
            {#each tests(b) as t (t.dir)}<span class="small" title="{t.label}: {t.verdict}">
                <Mark state={t.state} />
                {t.label}
              </span>{/each}
          </span>
        </a>
      {/each}
    </div>
    <p class="small faint" style="margin-top: 16px">
      {plural(list.length, 'build')}, every build of the runs Jenkins still holds. Bars share one time scale.
    </p>
  {:else}
    <p class="empty">{core.jenkins.ok ? 'Jenkins holds no builds yet.' : 'No builds have been read yet.'}</p>
  {/if}
</section>
