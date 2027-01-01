<!-- @component How long each past build of a product took. Where there are several products, one is chosen here. -->
<script lang="ts">
  import type { PastBuild } from '#lib/boundary';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';
  import TimeBars from './TimeBars.svelte';

  interface Props {
    /** The builds of the product, the oldest first; null when they cannot be read. */
    builds: PastBuild[] | null;
    /** The names of the products that there are for this kind of machine. */
    names: string[];
    /** The product shown; undefined where the builds name none. */
    product: string | undefined;
    onchoose: (product: string) => void;
  }
  const { builds, names, product, onchoose }: Props = $props();
</script>

{#snippet choice()}<Switch label="Product" options={names} chosen={product ?? ''} {onchoose} />{/snippet}
{#snippet only()}{`of ${names.join('')}`}{/snippet}

<Panel
  title="Build time"
  figure={names.length === 1 ? only : undefined}
  controls={names.length > 1 ? choice : undefined}
>
  {#if builds === null}
    <p class="missing">These figures cannot be read.</p>
  {:else if builds.some(({ durationMs }) => durationMs !== null)}
    <TimeBars {builds} />
  {:else}
    <p class="missing">Not recorded</p>
  {/if}
</Panel>
