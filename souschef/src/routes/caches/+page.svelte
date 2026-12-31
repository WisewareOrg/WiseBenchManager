<!-- @component What bakery holds for each project, which caches each build found, and the collector. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { ago, bytes, goDuration } from '#lib/format';
  import { buildHref } from '#lib/format';
  import Built from '#lib/components/build/Built.svelte';
  import { ask } from '#lib/ask';
  import { getMissing, getSpace, type Missing, type Space } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';
  import { n, pct, plural } from '#lib/words';
  import Lead from '#lib/components/Lead.svelte';
  import Mark from '#lib/components/Mark.svelte';
  import { cachesLead } from '#lib/lead';

  const live = getLive();
  $effect(() => live.use('caches'));
  const snapshot = $derived(live.caches ?? { health: { ok: true, error: null, at: null }, data: null, link: null });
  const c = $derived(snapshot.data);
  const builds = $derived(live.core!.builds.filter((b) => b.cache));
  const lead = $derived(cachesLead(live.core!, snapshot.health));
  const most = $derived(Math.max(1, ...builds.map((b) => b.cache!.wanted)));
  const holders = $derived(c?.projects[0] ? ` for ${c.projects.map((p) => p.slug).join(', ')}` : '');
  const names: Partial<Record<string, [string, string]>> = {
    sstate: ['Shared state', 'Built task output, reused by later builds'],
    downloads: ['Downloads', 'Fetched sources'],
    hashserv: ['Hash equivalence', 'Which outputs count as the same'],
  };
  let missing = $state<Missing[] | null>(null);
  let space = $state<Space | null>(null);
  let weighed = $state(false);
  $effect(() => {
    let timer: ReturnType<typeof globalThis.setTimeout> | undefined;
    let alive = true;
    // The server answers null until it has read the builds.
    const read = async () => {
      missing = await ask(getMissing());
      if (alive && !missing) timer = globalThis.setTimeout(() => void read(), 5000);
    };
    void read();
    void ask(getSpace()).then((x) => {
      space = x;
      weighed = true;
    });
    return () => {
      alive = false;
      globalThis.clearTimeout(timer);
    };
  });
  const heaviest = $derived(space?.recipes.slice(0, 12) ?? []);
</script>

<svelte:head><title>Caches · Souschef</title></svelte:head>

<div>
  <h1 class="title">Caches</h1>
  <p class="dim">
    Held by bakery{holders}. {#if snapshot.link}<a class="link" href={snapshot.link}>Open bakery</a>{/if}
  </p>
</div>
<Lead {lead} />
{#if !snapshot.health.ok}
  <div class="notice {c ? 'old' : 'bad'}" role="status">
    <Mark state={c ? 'unstable' : 'failed'} /><span>
      <b>{snapshot.health.error ?? 'Bakery is not answering'}.</b>{#if snapshot.health.at}
        Showing what it said {ago(snapshot.health.at, live.now)}.{/if}
    </span>
  </div>
{/if}

<div class="bake-cols">
  <section class="panel">
    <h2 class="head">What keeps missing</h2>
    <p class="small dim" style="margin: 4px 0 12px">
      Recipes built or packaged again more than once: the task time in all, and in how many of the {missing?.[0]?.of ??
        0} builds held.
    </p>
    {#if missing?.length}
      <Built
        list={missing}
        href={(m: Missing) =>
          `${buildHref(m.last.job, m.last.number, m.last.page)}/recipes/${encodeURIComponent(m.recipe)}`}
        limit={12}
      />
      <p class="small faint" style="margin-top: 12px">
        {missing.length > 12 ? `And ${n(missing.length - 12)} more. ` : ''}BitBake records that a recipe missed, not
        which input changed.
      </p>
    {:else}<p class="dim">
        {missing ? 'No recipe was built or packaged twice.' : 'Reading what the builds left…'}
      </p>{/if}
  </section>
  <section class="panel">
    <h2 class="head">What takes the space</h2>
    {#if space}
      <p class="small dim" style="margin: 4px 0 12px">
        {bytes(space.bytes)} of shared state from {plural(space.recipes.length, 'recipe')}. Versions counts the
        different results held of one task.
      </p>
      {#each heaviest as w (w.recipe)}
        <div class="weight small">
          <span class="cut">{w.recipe}</span>
          <span class="amount" style="width: {pct(w.bytes, heaviest[0]?.bytes ?? 1)}%"></span>
          <span class="nums">{bytes(w.bytes)}</span>
          <span class="nums dim">{plural(w.versions, 'version')}</span>
        </div>
      {/each}
      <p class="small faint" style="margin-top: 12px">
        Bakery does not say when a file was last used, so what could go cannot be told from this.
      </p>
    {:else}<p class="dim">{weighed ? 'Bakery did not list what it holds.' : 'Adding up what bakery holds…'}</p>{/if}
  </section>
</div>

<section class="panel">
  <div class="spread" style="margin-bottom: 16px">
    <h2 class="head">What each build found</h2>
    <span class="key">
      <span><i class="dot" style="height: 10px"></i>Found</span><span>
        <i class="dot miss" style="height: 10px"></i>Missing, so built
      </span>
    </span>
  </div>
  {#each builds as b (`${b.job}${String(b.number)}${b.board ?? ''}`)}
    {const k = $derived(b.cache!)}
    <div class="use" title="{n(k.reused)} found, {n(k.missed)} missing, of {n(k.wanted)} wanted">
      <a class="link" href={resolve(buildHref(b.job, b.number, b.page))}>{b.job} #{b.number}</a>
      <span class="small dim opt">{b.board}</span>
      <div class="split" style="width: {pct(k.wanted, most)}%">
        <i style="flex: {k.reused}"></i><i class="miss" style="flex: {k.missed}"></i>
      </div>
      <span class="nums">{k.hitRate !== null ? `${(k.hitRate * 100).toFixed(1)}%` : ''}</span>
      <span class="small dim nums opt">
        {k.push
          ? `${plural(k.push.uploaded, 'object')} uploaded`
          : `nothing uploaded${b.state === 'running' ? ' yet' : ''}`}
      </span>
    </div>
  {:else}
    <p class="empty">No build log shows cache use yet.</p>
  {/each}
  <p class="small faint" style="margin-top: 12px">
    Bar length is how many objects the build wanted. Found is the builder's own store plus bakery; each build page gives
    the split.
  </p>
</section>

{#if c}
  {#each c.projects as p (p.slug)}
    <div class="stores">
      {#each p.usage ?? [] as u (u.kind)}
        {const cfg = $derived(p.backends?.find((b) => b.kind === u.kind))}
        {const [name, what] = $derived(names[u.kind] ?? [u.kind, ''])}
        <div class="panel">
          <h2 class="head">
            {name}{#if cfg && !cfg.enabled}
              <span class="small faint">disabled</span>{/if}
          </h2>
          <p class="small faint">{what}</p>
          <div style="margin: 20px 0">
            {#if u.measured_at}
              <p class="display">{u.logical_bytes ? bytes(u.logical_bytes) : 'Empty'}</p>
              <p class="dim">{n(u.objects_count ?? 0)} objects, measured {ago(Date.parse(u.measured_at), live.now)}</p>
            {:else}
              <p class="dim">Bakery does not report a size for this cache.</p>
            {/if}
          </div>
          <p class="small faint keep">
            {u.retention_window ? `Kept ${goDuration(u.retention_window)}.` : 'No expiry.'}
            {u.quota_bytes === null ? 'No quota.' : `Quota ${bytes(u.quota_bytes)}.`}
          </p>
        </div>
      {:else}
        <div class="panel">
          <p class="dim">
            {p.usage === null
              ? "This account cannot read this project's usage."
              : 'No caches configured for this project.'}
          </p>
        </div>
      {/each}
    </div>
  {/each}
{/if}

<section class="panel">
  <div class="spread">
    <h2 class="head">Cleaning up</h2>
    <span class="dim">
      {c?.instance ? (c.instance.gc_enabled ? 'Collector on' : 'Collector off') : 'Collector unknown'}
    </span>
  </div>
  <p class="dim" style="margin-top: 8px">
    {#if c?.collections}
      {plural(c.collections, 'run')} recorded for this organisation.
    {:else if c?.instance}
      It has never run here.{#if c.instance.gc_enabled}
        It sweeps every {goDuration(c.instance.gc_interval)} and leaves anything newer than {goDuration(
          c.instance.gc_grace_period,
        )}.{/if}
    {:else}This account cannot read the collector's settings.{/if}
  </p>
</section>

<style>
  .weight {
    display: grid;
    grid-template-columns: minmax(0, 1.4fr) minmax(40px, 1fr) 80px 80px;
    gap: 12px;
    align-items: center;
    padding: 4px 0;
  }
</style>
