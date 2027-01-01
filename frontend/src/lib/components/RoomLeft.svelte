<!-- @component How much of its limit a value has used, as a bar, and the share that is left. -->
<script lang="ts">
  import type { Value } from '#lib/boundary';
  import { amount, bound, left, lookOf, STANDING_COLOURS } from '#lib/values';
  import StandsOut from './StandsOut.svelte';

  const { value }: { value: Value } = $props();

  /** Where the bar has the limit, in per cent of its width; what is right of it is beyond. */
  const LIMIT_AT = 80;
  const used = (share: number): number => Math.min(100, Math.max(0, 1 - share) * LIMIT_AT);
  const says = $derived(
    [amount(value.value, value.unit), ...value.limits.map((limit) => bound(limit, value.unit))].join(', '),
  );
</script>

{#if value.left !== null && value.standing}
  <span class="room" title={says}>
    <i style:width={`${String(used(value.left))}%`} style:background={`var(--${STANDING_COLOURS[value.standing]})`}></i>
    <u style:left={`${String(LIMIT_AT)}%`}></u>
  </span>
  <StandsOut look={lookOf(value.standing)} class={['share', { chip: lookOf(value.standing) }]}>
    {left(value.left)}
  </StandsOut>
{:else if value.standing === 'beyond'}
  <StandsOut look="red" class="share chip">beyond</StandsOut>
{/if}
