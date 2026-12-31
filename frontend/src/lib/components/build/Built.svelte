<!--
  @component Recipes the cache did not hold: the task time each cost and in how many builds it had to be built.
  `href` gives the page of one recipe.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { Missing } from '#lib/boundary';
  import { dur } from '#lib/words';

  const { list, href, limit }: { list: Missing[]; href: (m: Missing) => string; limit: number } = $props();
  const words = { compiled: 'compiled', built: 'built, nothing to compile', packaged: 'packaged again' };
  const most = $derived(Math.max(1, ...list.map((m) => m.spent_ms)));
</script>

{#each list.slice(0, limit) as m (m.recipe)}
  <div class="built small">
    <a class="link cut" href={resolve(href(m))}>{m.recipe}</a>
    <span class="dim cut opt">{m.how ? words[m.how] : m.layer || '–'}</span>
    <span class="amount" style="width: {(m.spent_ms / most) * 100}%"></span>
    <span class="nums">{dur(m.spent_ms) || '0 s'}</span>
    <span class={['nums', m.built * 2 > m.of && m.of > 1 ? 't-work' : 'dim']}>{m.built} of {m.of}</span>
  </div>
{/each}

<style>
  .built {
    display: grid;
    grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(40px, 1fr) 72px 64px;
    gap: 12px;
    align-items: center;
    padding: 4px 0;
  }
</style>
