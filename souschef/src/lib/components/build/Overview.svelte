<!--
  @component The overview of a build page: time, what the cache lacked, the image, what changed since the build before,
  and warnings. `base` is the build's page address.
-->
<script lang="ts">
  import { cache, imageByRecipe, timeline, timeSay } from '#lib/buildview';
  import type { Missing, ReadyRecord } from '#lib/boundary';
  import type { Lead as LeadSays } from '#lib/lead';
  import { dur, n, pct, plural, short } from '#lib/words';
  import Lead from '../Lead.svelte';
  import Built from './Built.svelte';
  import Changes from './Changes.svelte';
  import Clock from './Clock.svelte';
  import ImageMap from './ImageMap.svelte';

  const { got, job, base, lead }: { got: ReadyRecord; job: string; base: string; lead: LeadSays } = $props();
  const record = $derived(got.record);
  const c = $derived(cache(record));
  const image = $derived(imageByRecipe(record));
  const issues = $derived(
    record.calls.flatMap((x) => x.issues).filter((i, k, a) => a.findIndex((j) => j.message === i.message) === k),
  );
  const how = (h: string) => got.built.filter((m) => m.how === h).length;
  const split = $derived(
    [
      [how('compiled'), 'compiled'],
      [how('built'), 'built with nothing to compile'],
      [how('packaged'), 'only packaged again'],
    ]
      .filter(([k]) => k)
      .map(([k, words]) => `${String(k)} ${String(words)}`)
      .join(', ') + (got.built.length ? '.' : ''),
  );
  const took = $derived(timeline(record).length);
  /** How this build's time in BitBake compares with the build before. */
  const slower = (was: number) => {
    const d = took - was;
    if (Math.abs(d) < 1000) return `as long as the build before`;
    return `${dur(Math.abs(d))} ${d > 0 ? 'longer' : 'shorter'} than the build before`;
  };
</script>

<Lead {lead} />

<section class="panel">
  <div class="spread" style="margin-bottom: 8px">
    <h2 class="head">Where the time went</h2>
    <span class="small dim">{plural(record.calls.length, 'call')}</span>
  </div>
  <p class="dim" style="max-width: 80ch; margin-bottom: 20px">{timeSay(record)}</p>
  <Clock {record} />
</section>

<section class="panel">
  <h2 class="head">What the cache did not hold</h2>
  {#if split}
    <p class="dim" style="margin: 4px 0 12px">
      {split} Each with its task time, and in how many of this target's builds so far the cache did not hold it.
    </p>
  {/if}
  <Built list={got.built} href={(m: Missing) => `${base}/recipes/${encodeURIComponent(m.recipe)}`} limit={12} />
  {#if got.built.length > 12}<p class="small faint" style="margin-top: 8px">
      and {got.built.length - 12} more, on Recipes
    </p>{:else if !got.built.length}<p class="small dim">Every recipe came from the cache or was already there.</p>{/if}
</section>

<div class="stores">
  <section class="panel">
    <h2 class="head">Cache</h2>
    <p class="title" style="margin: 8px 0 12px">
      {c.wanted ? `${pct(c.builder + c.bakery, c.wanted).toFixed(1)}%` : '–'}
    </p>
    <div class="cache-split">
      <i class="builder" style="flex: {c.builder}"></i><i class="bakery" style="flex: {c.bakery}"></i><i
        class="miss"
        style="flex: {c.missing}"
      ></i>
    </div>
    <dl class="small" style="margin-top: 12px">
      <div class="spread">
        <dt><i class="dot"></i>On the builder</dt>
        <dd>{n(c.builder)}</dd>
      </div>
      <div class="spread">
        <dt><i class="dot" style="background: var(--cache-far)"></i>From bakery</dt>
        <dd>{n(c.bakery)}</dd>
      </div>
      <div class="spread">
        <dt><i class="dot miss"></i>Missing, so built</dt>
        <dd>{n(c.missing)}</dd>
      </div>
    </dl>
    {#if c.bakery === 0 && c.wanted}<p class="small faint" style="margin-top: 8px">
        Nothing was fetched from bakery in this build.
      </p>{/if}
  </section>
  <section class="panel">
    <h2 class="head">Image</h2>
    {#if image}
      <p class="title" style="margin: 8px 0 12px">
        {(image.rootfsKib / 1024).toFixed(0)} MiB
        <span class="small dim">root filesystem</span>
      </p>
      <ImageMap recipes={image.recipes} {base} open={null} wide />
    {:else}<p class="dim" style="margin-top: 8px">The run kept no list of what is in the image.</p>{/if}
  </section>
</div>

{#if got.layers}
  {const before = $derived(got.layers)}
  <section class="panel">
    <h2 class="head">Since {job} #{before.number}, the build before</h2>
    <p class="dim" style="margin: 4px 0 12px">
      BitBake took {slower(before.duration_ms)}.
      {#if before.commit === record.commit}Same commit, {short(record.commit)}.{:else}Commit {short(before.commit)} → {short(
          record.commit,
        )}.{/if}
    </p>
    {#each before.changes as l (l.name)}
      <div class="spread small" style="padding: 3px 0">
        <span>{l.name}</span>
        <span class="mono dim">{l.was.slice(0, 32) || 'new'} → {l.now.slice(0, 32) || 'gone'}</span>
      </div>
    {:else}<p class="small dim">No layer changed.</p>{/each}
  </section>
{/if}
{#if got.image && image}
  <section class="panel"><Changes since={got.image} {job} rootfs={image.rootfsKib} limit={12} /></section>
{/if}

{#if issues.length}
  <section class="panel">
    <h2 class="head">{plural(issues.length, 'warning')}</h2>
    <ul class="small dim" style="margin-top: 12px">
      {#each issues as i (i.message)}<li style="margin-top: 8px" title={i.message}>
          <span
            class="cut"
            style="white-space: normal; display: -webkit-box; -webkit-line-clamp: 3;
              -webkit-box-orient: vertical; overflow: hidden"
          >
            {#if i.recipe}<b style="color: var(--ink)">{i.recipe}</b>{/if}
            {i.message.replace(/^(WARNING|ERROR): /, '')}
          </span>
        </li>{/each}
    </ul>
  </section>
{/if}
