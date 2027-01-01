<!-- @component Why a test failed. Of a long reason only the beginning is shown until the rest is asked for. -->
<script lang="ts">
  const { text }: { text: string } = $props();

  const LINES = 8;
  const CHARACTERS = 600;
  const beginning = $derived(text.split('\n').slice(0, LINES).join('\n').slice(0, CHARACTERS));
  let whole = $state(false);
</script>

{#if beginning === text}
  <p class="reason">{text}</p>
{:else}
  <p class="reason">{whole ? text : `${beginning}…`}</p>
  <button class="unfold" aria-expanded={whole} onclick={() => (whole = !whole)}>
    {whole ? 'Show less' : 'Show the whole reason'}
  </button>
{/if}
