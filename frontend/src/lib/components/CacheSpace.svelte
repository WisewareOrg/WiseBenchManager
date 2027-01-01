<!-- @component How much space each piece of software takes in a build cache, the most first. -->
<script lang="ts">
  import type { Cache } from '#lib/boundary';
  import { size } from '#lib/format';

  interface Props {
    /** What the cache is called. */
    name: string;
    software: Cache['software'];
  }
  const { name, software }: Props = $props();
  const title = $derived(`What takes the space in ${name}`);
  const most = $derived(Math.max(1, ...(software ?? []).map(({ bytes }) => bytes)));
</script>

<div class="card" role="group" aria-label={title}>
  <p class="caption">{title}</p>
  {#if !software}
    <p class="missing">Not read</p>
  {:else if software.length === 0}
    <p class="missing">Nothing in it.</p>
  {:else}
    <ul class="spaces">
      {#each software as { software: piece, bytes } (piece)}
        <li class="cells">
          <span class="cut" title={piece}>{piece}</span>
          <span><i class="length" style:width={`${String((bytes / most) * 100)}%`}></i></span>
          <span>{size(bytes)}</span>
        </li>
      {/each}
    </ul>
  {/if}
</div>
