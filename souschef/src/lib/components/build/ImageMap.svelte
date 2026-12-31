<!--
  @component The recipes of an image as areas, each a link to its packages. `open` names the
  one shown.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { treemap, type ImageRecipe } from '#lib/buildview';
  import { size } from '#lib/words';

  const {
    recipes,
    base,
    open,
    wide = false,
  }: { recipes: ImageRecipe[]; base: string; open: string | null; wide?: boolean } = $props();
  let width = $state(0);
  let height = $state(0);
  /** Whether a line of text fits a tile this many percent wide, below the lines already in it. */
  const fits = (text: string, w: number, h: number, lines: number) =>
    text.length * 7.2 + 10 <= (w / 100) * width && lines * 16 + 6 <= (h / 100) * height;
</script>

<div class="map" bind:clientWidth={width} bind:clientHeight={height} style={wide ? 'aspect-ratio: 16 / 7' : undefined}>
  {#each treemap(recipes) as t (t.recipe)}
    <a
      aria-current={open === t.recipe ? 'true' : undefined}
      href={resolve(`${base}/image/${encodeURIComponent(t.recipe)}`)}
      style="left: {t.x}%; top: {t.y}%; width: {t.w}%; height: {t.h}%"
      title="{t.recipe}, {size(t.sizeKib * 1024)}"
    >
      {#if fits(t.recipe, t.w, t.h, 1)}<b style="font-weight: 600; display: block">{t.recipe}</b>
        {#if fits('100.0 MiB', t.w, t.h, 2)}<span>{size(t.sizeKib * 1024)}</span>{/if}{/if}
    </a>
  {/each}
</div>
