<!--
  @component The image section of a build page: every recipe of the image by size, and the packages of the one named
  by `open`. `base` is the build's page address.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { imageByRecipe, recipes as buildRecipes, treemap } from '$lib/buildview';
  import type { BuildRecord } from '$lib/records';
  import { pct, plural, size } from '$lib/words';

  const { record, base, open }: { record: BuildRecord; base: string; open: string | null } = $props();
  const image = $derived(imageByRecipe(record));
  const layerOf = $derived(Object.fromEntries(buildRecipes(record).map((r) => [r.recipe, r.layer])));
  const ours = $derived(
    new Set(
      Object.entries(record.calls.findLast((x) => x.layers)?.layers ?? {})
        .filter(([, rev]) => record.commit && rev.includes(record.commit.slice(0, 7)))
        .map(([name]) => name),
    ),
  );
  const neededBy = (needed: string[]) => {
    if (!needed.length) return 'Installed directly';
    const more = needed.length > 6 ? ` and ${String(needed.length - 6)} more` : '';
    return `Needed by ${needed.slice(0, 6).join(', ')}${more}`;
  };
  const total = $derived(image?.recipes.reduce((s, r) => s + r.sizeKib, 0) ?? 0);
  const chosen = $derived(image?.recipes.find((r) => r.recipe === open) ?? null);
</script>

{#if !image}
  <p class="empty">This build made no image.</p>
{:else}
  <section class="panel">
    <p class="display">
      {image.rootfsKib ? `${(image.rootfsKib / 1024).toFixed(0)} MiB` : '–'} <span class="faint">root filesystem</span>
    </p>
    <p class="dim" style="margin-top: 8px">
      {plural(image.packages, 'package')} from {plural(image.recipes.length, 'recipe')}, {size(total * 1024)} added up.
    </p>
  </section>
  <div class="bake-cols">
    <section class="panel">
      <div class="map">
        {#each treemap(image.recipes) as t (t.recipe)}
          <a
            class={{ ours: ours.has(layerOf[t.recipe] ?? '') }}
            aria-current={open === t.recipe ? 'true' : undefined}
            href={resolve(`${base}/image/${encodeURIComponent(t.recipe)}`)}
            style="left: {t.x}%; top: {t.y}%; width: {t.w}%; height: {t.h}%"
            title="{t.recipe}, {size(t.sizeKib * 1024)}"
          >
            {#if t.w > 7.5 && t.h > 7}<b style="font-weight: 600; display: block">{t.recipe}</b>{#if t.h > 14}<span>
                  {size(t.sizeKib * 1024)}
                </span>{/if}{/if}
          </a>
        {/each}
      </div>
      <p class="small faint" style="margin-top: 8px">
        Area is size. Recipes from this repository's own layer are marked.
      </p>
    </section>
    <section class="panel">
      {#if chosen}
        <h2 class="head">{chosen.recipe} <span class="small faint">{chosen.version}</span></h2>
        <p class="dim" style="margin: 4px 0 12px">
          {size(chosen.sizeKib * 1024)}, {pct(chosen.sizeKib, total).toFixed(1)}% of the image. {chosen.licence
            ? `Licence ${chosen.licence}.`
            : 'No licence recorded.'}
        </p>
        {#each chosen.packages as p (p.name)}
          <div class="small" style="padding: 4px 0">
            <div class="spread">
              <b style="font-weight: 600">{p.name}</b><span class="nums dim">{size(p.sizeKib * 1024)}</span>
            </div>
            <div class="faint">
              {neededBy(p.neededBy)}
            </div>
          </div>
        {/each}
        <p class="small" style="margin-top: 12px"><a class="link" href={resolve(`${base}/image`)}>All recipes</a></p>
      {:else}
        <h2 class="head">The twelve largest</h2>
        {#each image.recipes.slice(0, 12) as r (r.recipe)}
          <div class="spread small" style="padding: 4px 0">
            <a class="link" href={resolve(`${base}/image/${encodeURIComponent(r.recipe)}`)}>{r.recipe}</a><span
              class="nums dim"
            >
              {size(r.sizeKib * 1024)}
            </span>
          </div>
        {/each}
        {#if open}<p class="small dim" style="margin-top: 12px">No recipe named “{open}” is in the image.</p>{/if}
      {/if}
    </section>
  </div>
{/if}
