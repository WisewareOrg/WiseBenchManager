<!-- @component The space that the images which Jenkins still keeps take together. -->
<script lang="ts">
  import type { KeptImages } from '#lib/boundary';
  import { clock, size } from '#lib/format';
  import { foldedOnPhone } from '#lib/view.svelte';
  import Panel from './Panel.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    images: KeptImages;
    /** When Jenkins was read last, while it does not answer. */
    readAt: number | null;
  }
  const { images, readAt }: Props = $props();
  const view = foldedOnPhone();

  const { bytes, knownBytes, count, sizeUnknown, stale } = $derived(images);
  const sum = $derived.by(() => {
    if (bytes !== null) return size(bytes);
    return knownBytes > 0 ? `at least ${size(knownBytes)}` : 'Not recorded';
  });
</script>

{#snippet doubt()}
  {#if stale && readAt !== null}
    <StandsOut look="yellow" class="chip">{`Not read since ${clock(readAt)}, may be out of date`}</StandsOut>
  {/if}
{/snippet}

<Panel title="Kept images" columns={3} {view}>
  {#snippet figure()}
    {#if view.folded}<span>{sum}</span>{@render doubt()}{/if}
  {/snippet}
  {#if sum === 'Not recorded'}
    <p class="missing">{sum}</p>
  {:else}
    <div class="card gauge">
      <b class="large">{sum}</b>
      <span>{`taken by ${String(count)} ${count === 1 ? 'image' : 'images'}`}</span>
      {#if sizeUnknown > 0}<span class="minor">{`${String(sizeUnknown)} not read`}</span>{/if}
    </div>
  {/if}
  {@render doubt()}
</Panel>
