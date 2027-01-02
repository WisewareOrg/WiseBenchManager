<!-- @component How long each past build of a product took. Where there are several products, one is chosen here. -->
<script lang="ts">
  import type { ProductHistory } from '#lib/boundary';
  import Loading from './Loading.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';
  import TimeBars from './TimeBars.svelte';

  interface Props {
    /** The builds of the product; undefined on its way, and null when it cannot be read. */
    history: ProductHistory | null | undefined;
    /** The names of the products that there are for this kind of machine. */
    names: string[];
    /** The product shown; undefined where the builds name none. */
    product: string | undefined;
    onchoose: (product: string) => void;
  }
  const { history, names, product, onchoose }: Props = $props();
</script>

{#snippet choice()}<Switch label="Product" options={names} chosen={product} {onchoose} />{/snippet}
{#snippet only()}{`of ${names.join('')}`}{/snippet}

<Panel
  title="Build time"
  figure={names.length === 1 ? only : undefined}
  controls={names.length > 1 ? choice : undefined}
>
  {#if history === undefined}
    <Loading within />
  {:else if history === null}
    <p class="missing">These figures cannot be read.</p>
  {:else if history.builds.some(({ durationMs }) => durationMs !== null)}
    <TimeBars builds={history.builds} />
  {:else}
    <p class="missing">Not recorded</p>
  {/if}
</Panel>
