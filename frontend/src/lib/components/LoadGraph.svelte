<!-- @component How much of a part of the machine was in use over the course of a build, and at one moment of it. -->
<script lang="ts">
  import { area } from '#lib/builds';
  import { duration, share } from '#lib/format';

  interface Props {
    title: string;
    /** The share in use in each stretch of time; null where nothing was recorded. */
    shares: Array<number | null>;
    /** How many such stretches the whole axis is long. */
    length: number;
    /** The stretch that is read out, and the moment in it, in seconds from the start. */
    at: number;
    moment: number;
  }
  const { title, shares, length, at, moment }: Props = $props();
  const one = $derived(shares[at]);
</script>

<div class="timed load">
  <span class="second">{title}</span>
  {#if shares.some((known) => known !== null)}
    <svg role="img" aria-label={title} viewBox={`0 0 ${String(length)} 100`} preserveAspectRatio="none">
      <path d={area(shares)} fill="var(--amount)" />
      <path class="base" d={`M0 100H${String(length)}`} />
    </svg>
    <span class={{ minor: typeof one !== 'number' }}>
      {typeof one === 'number' ? share(one, 1) : `none at ${duration(moment * 1000)}`}
    </span>
  {:else}
    <span class="missing">Not recorded</span>
  {/if}
</div>
