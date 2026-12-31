<!-- @component Every build Jenkins still holds, filtered to one target when `?board=` names it. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import { buildHref } from '$lib/format';
  import { getLive } from '$lib/live.svelte';
  import { clock, dur, pct, plural, short } from '$lib/words';
  import Lead from '$lib/components/Lead.svelte';
  import Mark from '$lib/components/Mark.svelte';
  import { buildsLead, newestBuilds } from '$lib/lead';

  const live = getLive();
  const core = $derived(live.core!);
  const boards = $derived([...new Set(core.builds.map((b) => b.board).filter((l): l is string => l !== null))].sort());
  const board = $derived(page.url.searchParams.get('board'));
  const list = $derived(core.builds.filter((b) => !board || b.board === board));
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
      {#each list as b (`${b.job}${String(b.number)}${b.board ?? ''}`)}
        {const ms = $derived(b.durationMs ?? (b.startedAt ? live.now - b.startedAt : 0))}
        <a
          class={['run-row', nowBad.includes(b) && 'now-bad']}
          href={resolve(buildHref(b.job, b.number, b.board))}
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
          <div class="track" title="{b.state}, {dur(ms)}"><i class={b.state} style="width: {pct(ms, max)}%"></i></div>
          <span class="nums">{dur(ms)}</span>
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
