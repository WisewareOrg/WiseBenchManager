<!--
  @component The overview of a build page: time, cache, image, what changed since the previous build, and warnings.
  `base` is the build's page address.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { cache, changes, imageByRecipe, outcomeSentence, recipes, timeSay, treemap } from '#lib/buildview';
  import type { BuildRecord, PreviousBuild } from '#lib/records';
  import type { Lead as LeadSays } from '#lib/lead';
  import { dur, n, pct, plural, size } from '#lib/words';
  import Lead from '../Lead.svelte';
  import Clock from './Clock.svelte';

  const {
    record,
    previous,
    base,
    lead,
  }: { record: BuildRecord; previous: PreviousBuild | null; base: string; lead: LeadSays } = $props();
  const all = $derived(recipes(record));
  const slow = $derived(all.filter((r) => r.compiled).slice(0, 5));
  const c = $derived(cache(record));
  const image = $derived(imageByRecipe(record));
  const diff = $derived(changes(record, previous));
  const issues = $derived(
    record.calls.flatMap((x) => x.issues).filter((i, k, a) => a.findIndex((j) => j.message === i.message) === k),
  );
  const ours = $derived(
    new Set(
      Object.entries(record.calls.findLast((x) => x.layers)?.layers ?? {})
        .filter(([, rev]) => record.commit && rev.includes(record.commit.slice(0, 7)))
        .map(([name]) => name),
    ),
  );
  const layerOf = $derived(Object.fromEntries(all.map((r) => [r.recipe, r.layer])));
</script>

<Lead {lead} />

<section class="panel">
  <div class="spread" style="margin-bottom: 8px">
    <h2 class="head">Where the time went</h2>
    <span class="small dim">{plural(record.calls.length, 'call')}</span>
  </div>
  <p class="dim" style="max-width: 80ch; margin-bottom: 20px">{timeSay(record)}</p>
  <Clock {record} {base} />
</section>

<div class="stores">
  <section class="panel">
    <h2 class="head">Compiled</h2>
    <p class="title" style="margin: 8px 0 12px">{outcomeSentence(record)}</p>
    {#each slow as r (r.recipe)}
      <div class="spread small">
        <a class="link" href={resolve(`${base}/recipes/${encodeURIComponent(r.recipe)}`)}>{r.recipe}</a><span
          class="dim nums"
        >
          {dur(r.taskMs)}
        </span>
      </div>
    {:else}<p class="small dim">No recipe ran a compile task.</p>{/each}
  </section>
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
        {image.rootfsKib ? `${(image.rootfsKib / 1024).toFixed(0)} MiB` : '–'}
        <span class="small dim">root filesystem</span>
      </p>
      <div class="map" style="aspect-ratio: 16 / 7">
        {#each treemap(image.recipes) as t (t.recipe)}
          <a
            class={{ ours: ours.has(layerOf[t.recipe] ?? '') }}
            href={resolve(`${base}/image/${encodeURIComponent(t.recipe)}`)}
            style="left: {t.x}%; top: {t.y}%; width: {t.w}%; height: {t.h}%"
            title="{t.recipe}, {size(t.sizeKib * 1024)}"
          >
            {#if t.w > 12 && t.h > 10}{t.recipe}{/if}
          </a>
        {/each}
      </div>
    {:else}<p class="dim" style="margin-top: 8px">This build made no image.</p>{/if}
  </section>
</div>

{#if previous}
  <section class="panel">
    <h2 class="head">Since {previous.job} #{previous.number}, the previous build of this target</h2>
    <div class="small" style="margin-top: 12px">
      {#each diff.layers as l (l.name)}<div class="spread">
          <span>{l.name}</span><span class="mono dim">{(l.was ?? 'new').slice(0, 24)} → {l.rev.slice(0, 24)}</span>
        </div>{/each}
      {#if !diff.layers.length}<p class="dim">No layer changed.</p>{/if}
      <p class="dim" style="margin-top: 8px">
        Packages: {n(diff.added.length)} added, {n(diff.removed.length)} removed, {n(diff.changed.length)} changed.
        {#if diff.rootfsDelta !== null}Image {diff.rootfsDelta >= 0 ? 'grew' : 'shrank'} by {size(
            Math.abs(diff.rootfsDelta) * 1024,
          )}.{/if}
      </p>
    </div>
  </section>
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
