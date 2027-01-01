<!-- @component How much of a part of the machine was in use over the course of a build. -->
<script lang="ts">
  import { share } from '#lib/format';
  import { area } from '#lib/builds';

  interface Props {
    title: string;
    /** The share in use in each stretch of time; null where nothing was recorded. */
    shares: Array<number | null> | undefined;
    /** How many such stretches the whole axis is long. */
    length: number;
    /** The stretch that is read out; undefined for none. */
    at: number | undefined;
  }
  const { title, shares, length, at }: Props = $props();
  const known = $derived(shares?.some((one) => one !== null));
  const figure = $derived.by(() => {
    const one = at === undefined ? undefined : shares?.[at];
    return typeof one === 'number' ? share(one, 1) : 'not recorded';
  });
</script>

<div class="timed load">
  <span class="second">{title}</span>
  {#if shares && known}
    <svg role="img" aria-label={title} viewBox={`0 0 ${String(length)} 100`} preserveAspectRatio="none">
      <path d={area(shares)} fill="var(--amount)" />
      <path class="base" d={`M0 100H${String(length)}`} />
    </svg>
    {#if at === undefined}<span class="minor scaled"><span>100 %</span><span>0</span></span>{:else}<span>
        {figure}
      </span>{/if}
  {:else}
    <span class="missing">Not recorded</span>
  {/if}
</div>
