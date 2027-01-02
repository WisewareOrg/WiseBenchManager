<!-- @component The measured values with a limit of zero, each with its latest figure. A row opens to the value in every
run. -->
<script lang="ts">
  import type { Margin } from '#lib/boundary';
  import { pressed } from '#lib/rows';
  import { amount, bound, marginKey, nameAmong } from '#lib/values';
  import Panel from './Panel.svelte';
  import StandsOut from './StandsOut.svelte';
  import ValueRow from './ValueRow.svelte';

  interface Props {
    project: string;
    machine: string;
    margins: Margin[];
    /** What is said when there is no such value. */
    none: string;
  }
  const { project, machine, margins, none }: Props = $props();

  /** The row that is open; empty for none. */
  let open = $state('');

  /** The values with their limits of zero alone, beyond which a value stands out. None can be close to zero. */
  const rows = $derived(
    margins.map((margin) => {
      const limits = margin.value.limits.filter((limit) => limit.bound === 0);
      return { margin, limits, look: limits.some((limit) => limit.distance < 0) ? ('red' as const) : null };
    }),
  );
</script>

<Panel title="Limits of zero">
  {#if margins.length > 0}
    <div>
      <div class="row cells heads of-zero">
        <span>Value and requirement</span><span>Limit</span><span>Latest</span>
      </div>
      <ul class="opening" aria-label="Measured values">
        {#each rows as { margin, limits, look } (marginKey(margin))}
          <ValueRow
            {project}
            {machine}
            {margin}
            name={nameAmong(margin, margins)}
            {limits}
            columns="of-zero"
            open={marginKey(margin) === open}
            onpress={() => (open = pressed(open, marginKey(margin)))}
          >
            <span class="minor">{limits.map((limit) => bound(limit, margin.value.unit)).join(', ')}</span>
            <StandsOut {look} class={['share', { chip: look }]}>
              {amount(margin.value.value, margin.value.unit)}
            </StandsOut>
          </ValueRow>
        {/each}
      </ul>
    </div>
  {:else}
    <p class="missing">{none}</p>
  {/if}
</Panel>
