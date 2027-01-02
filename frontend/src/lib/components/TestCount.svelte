<!-- @component How many tests of a test run failed, or passed where none did. -->
<script lang="ts">
  import StandsOut from './StandsOut.svelte';

  interface Props {
    /** Null when it is not known. */
    passed: number | null;
    failed: number;
    /** What is said of a test run that failed without a test that did; empty for any other. */
    broken: string;
  }
  const { passed, failed, broken }: Props = $props();
  const trouble = $derived(failed > 0 ? `${String(failed)} failed` : broken);
</script>

{#if trouble}
  <StandsOut look="red" class="chip">{trouble}</StandsOut>
{:else if passed === null}
  <span class="minor">not recorded</span>
{:else}
  <span>{passed === 0 ? 'none passed' : `${String(passed)} passed`}</span>
{/if}
