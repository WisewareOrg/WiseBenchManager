<!-- @component How many tests failed. -->
<script lang="ts">
  import StandsOut from './StandsOut.svelte';

  interface Props {
    failed: number;
    /** What is said when none did. */
    otherwise: string;
  }
  const { failed, otherwise }: Props = $props();
</script>

<span aria-live="polite">
  {#if failed > 0}
    <StandsOut look="red" class="chip">{`${String(failed)} failed`}</StandsOut>
  {:else}
    {otherwise}
  {/if}
</span>
