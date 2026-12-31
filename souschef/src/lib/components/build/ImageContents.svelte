<!--
  @component What the image of one build holds, on the page that lists images: its size, the recipes that weigh most and
  what changed since the image before.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { imageByRecipe } from '#lib/buildview';
  import { buildHref } from '#lib/format';
  import { ask, recordUrl, type RecordState } from '#lib/records';
  import type { BuildItem } from '#lib/types';
  import { plural, size } from '#lib/words';
  import Changes from './Changes.svelte';
  import ImageMap from './ImageMap.svelte';

  const { build }: { build: BuildItem } = $props();
  const url = $derived(recordUrl(build.job, build.number, build.board));
  let got = $state<RecordState | null>(null);
  $effect(() => {
    let alive = true;
    void ask<RecordState>(url).then((x) => {
      if (alive) got = x;
    });
    return () => {
      alive = false;
    };
  });
  const base = $derived(buildHref(build.job, build.number, build.board));
  const image = $derived(got?.status === 'ready' ? imageByRecipe(got.record) : null);
</script>

{#if got?.status === 'ready' && image}
  <div class="bake-cols" style="margin-top: 8px">
    <section class="panel">
      <p>
        <b class="title">{(image.rootfsKib / 1024).toFixed(0)} MiB</b>
        <span class="dim">
          root filesystem, {plural(image.packages, 'package')} from {plural(image.recipes.length, 'recipe')}
        </span>
      </p>
      <div style="margin-top: 12px"><ImageMap recipes={image.recipes} {base} open={null} wide /></div>
    </section>
    <section class="panel">
      {#if got.image}<Changes since={got.image} job={build.job} rootfs={image.rootfsKib} limit={12} />
        <h2 class="head" style="margin: 20px 0 8px">What weighs most</h2>
      {:else}<h2 class="head" style="margin-bottom: 8px">What weighs most</h2>{/if}
      {#each image.recipes.slice(0, 8) as r (r.recipe)}
        <div class="spread small" style="padding: 3px 0">
          <a class="link" href={resolve(`${base}/image/${encodeURIComponent(r.recipe)}`)}>{r.recipe}</a>
          <span class="nums dim">{size(r.sizeKib * 1024)}</span>
        </div>
      {/each}
    </section>
  </div>
{:else if got}
  <p class="small faint" style="margin-top: 8px">This run kept no list of what is in its image.</p>
{/if}
