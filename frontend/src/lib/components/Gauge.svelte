<!-- @component How far something is or how full, as a half circle with its figure inside and a word under it. -->
<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    /** From 0 to 1. */
    share: number;
    figure: string;
    colour: 'live' | 'ok' | 'amount';
    children: Snippet;
  }
  const { share, figure, colour, children }: Props = $props();
  const ARC = 'M14 70A56 56 0 0 1 126 70';
</script>

<div class="card gauge">
  <div class="dial">
    <svg viewBox="0 0 140 76" aria-hidden="true">
      <path d={ARC} stroke="var(--line)" />
      <path d={ARC} stroke={`var(--${colour})`} pathLength="100" stroke-dasharray={`${String(share * 100)} 100`} />
    </svg>
    <b>{figure}</b>
  </div>
  <div>{@render children()}</div>
</div>
