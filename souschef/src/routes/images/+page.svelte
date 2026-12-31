<!-- @component The images each target's builds archived: the newest with its test verdict, then the older ones. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { buildHref, testHref } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import { clock, plural, short, size } from '#lib/words';
  import Bar from '#lib/components/Bar.svelte';
  import ImageContents from '#lib/components/build/ImageContents.svelte';
  import Mark from '#lib/components/Mark.svelte';
  import { downloadHref } from '#lib/components/links';
  import { itemKey, type BuildItem } from '#lib/types';

  const live = getLive();
  const core = $derived(live.core!);
  const boards = $derived([...new Set(core.builds.map((b) => b.board).filter((l): l is string => l !== null))].sort());
  /**
   * How the image fared: the last test run of its own run and target, by the order the pipeline declared. Never
   * guessed from the commit alone.
   */
  const tested = (b: BuildItem) => {
    const t = core.tests
      .filter((x) => x.build === itemKey(b.job, b.number, b.board))
      .sort((a, c) => c.order - a.order)
      .at(0);
    return t
      ? {
          t,
          state: t.state,
          text: t.state === 'running' ? `Being tested, ${t.verdict.replace(/^[^,]*, /, '')}` : t.verdict,
        }
      : { t: null, state: 'notreached', text: 'Not tested' };
  };
</script>

<svelte:head><title>Images · Souschef</title></svelte:head>

<h1 class="title">Images</h1>
{#each boards as board (board)}
  {const list = $derived(core.builds.filter((b) => b.board === board && b.image))}
  {const [b, ...old] = $derived(list)}
  {const soon = $derived(core.builds.find((b) => b.board === board && b.state === 'running' && !b.image))}
  <section>
    <h2 class="head" style="margin-bottom: 16px">{board}</h2>
    {#if !b}
      <div class="panel">
        <p class="title">No image yet</p>
        <p class="dim" style="margin-top: 8px">
          {#if soon}<a class="link" href={resolve(buildHref(soon.job, soon.number, soon.board))}>
              {soon.job} #{soon.number}
            </a> is building one now.{:else}No build Jenkins still holds archived one.{/if}
        </p>
        {#if soon && soon.progress !== null}<div style="margin-top: 16px; max-width: 480px">
            <Bar p={soon.progress} />
          </div>{/if}
      </div>
    {:else}
      {const v = $derived(tested(b))}
      <div class={['panel', 'newest', v.state === 'failed' && 'failed', v.state === 'passed' && 'passed']}>
        <div>
          <p class="small faint">
            Newest, from <a class="link" href={resolve(buildHref(b.job, b.number, b.board))}>
              {b.job} #{b.number}
            </a>{b.startedAt ? ` at ${clock(b.startedAt)}` : ''}
          </p>
          <p class="title" style="margin: 4px 0">
            <Mark state={v.state} />
            {#if v.t}<a href={resolve(testHref(v.t.job, v.t.number, v.t.board, v.t.dir))}>
                {v.text}
              </a>{:else}{v.text}{/if}
          </p>
          <p class="dim cut"><span class="mono">{short(b.commit)}</span> {b.commitMessage ?? ''}</p>
          <p class="small faint mono" style="margin-top: 8px">{b.image!.name}</p>
        </div>
        <a class="btn" href={resolve(downloadHref(b.job, b.number, b.image!.path))} download>
          Download, {size(b.image!.size)}
        </a>
      </div>
      <ImageContents build={b} />
      <div class="rows" style="margin-top: 8px">
        {#each old as o (`${o.job}${String(o.number)}`)}
          {const t = $derived(tested(o))}
          <div style="grid-template-columns: 16px 130px minmax(0, 1fr) minmax(0, 1.4fr) 80px auto">
            <Mark state={t.state} /><a class="link" href={resolve(buildHref(o.job, o.number, o.board))}>
              {o.job} #{o.number}
            </a><span>{t.text}</span>
            <span class="dim cut"><span class="mono">{short(o.commit)}</span> {o.commitMessage ?? ''}</span>
            <span class="nums dim">{size(o.image!.size)}</span>
            <a class="link" href={resolve(downloadHref(o.job, o.number, o.image!.path))} download> Download </a>
          </div>
        {/each}
      </div>
      <p class="small faint" style="margin-top: 12px">
        {plural(core.builds.filter((x) => x.board === board && !x.image).length, 'other build')} of this board archived no
        image, or Jenkins has dropped it.
      </p>
    {/if}
  </section>
{:else}
  <p class="empty">No target is known yet.</p>
{/each}
