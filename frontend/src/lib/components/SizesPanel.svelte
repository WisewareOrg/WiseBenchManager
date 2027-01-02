<!-- @component The size of each image, in the order of the builds. Where there are several images, one is chosen here. -->
<script lang="ts">
  import type { ImageHistory } from '#lib/boundary';
  import { growth, size } from '#lib/format';
  import { imageSizes, span } from '#lib/sizes';
  import Loading from './Loading.svelte';
  import Panel from './Panel.svelte';
  import SizeBars from './SizeBars.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    /** Undefined on its way, and null when it cannot be read. */
    history: ImageHistory | null | undefined;
    /** The names of the images that there are for this kind of machine. */
    names: string[];
    name: string;
    onchoose: (name: string) => void;
  }
  const { history, names, name, onchoose }: Props = $props();

  const sizes = $derived(history ? imageSizes(history) : []);
  const over = $derived(span(sizes));
  const newest = $derived(sizes.at(-1)?.bytes ?? null);
  const figure = $derived(
    [
      newest === null ? 'newest not recorded' : `newest ${size(newest)}`,
      ...(over.known > 1 ? [`${growth(over.grew)} over ${String(over.known)} images`] : []),
    ].join(', '),
  );
</script>

{#snippet choice()}<Switch label="Image" options={names} chosen={name} {onchoose} />{/snippet}
{#snippet sum()}{figure}{/snippet}

<Panel
  title="Size of each image"
  columns={7}
  figure={over.known > 0 ? sum : undefined}
  controls={names.length > 1 ? choice : undefined}
>
  {#if history === undefined}
    <Loading within />
  {:else if history === null}
    <p class="missing">These images cannot be read.</p>
  {:else if sizes.length === 0}
    <p class="missing">No image yet.</p>
  {:else if over.known === 0}
    <p class="missing">Not recorded</p>
  {:else}
    <SizeBars title="Size of each image" {sizes} />
  {/if}
</Panel>
