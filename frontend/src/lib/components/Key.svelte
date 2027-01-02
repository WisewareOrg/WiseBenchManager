<!-- @component What the colours of a graph mean; only those that are in view. -->
<script lang="ts">
  interface Props {
    /** The word and the colour of each meaning. */
    meanings: Array<{ word: string; colour: string; dotted?: boolean }>;
  }
  const { meanings }: Props = $props();
</script>

<ul class="key" aria-label="Key">
  {#each meanings as { word, colour, dotted } (word)}
    <li><i class={{ dotted }} style:--swatch={`var(--${colour})`}></i>{word}</li>
  {/each}
</ul>
