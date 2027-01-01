<!-- @component A limit of a measured value: what it allows, the requirement behind it, and how far the value is from it. -->
<script lang="ts">
  import type { Limit } from '#lib/boundary';
  import { bound, distance } from '#lib/values';

  const { limit, unit }: { limit: Limit; unit: string | null } = $props();
</script>

<span>{bound(limit, unit)}</span>
{#if limit.requirement}
  <span class="tag">{limit.requirement}</span>
{:else}
  <span class="minor">requirement not recorded</span>
{/if}
<span class="amount">{distance(limit, unit)}</span>
