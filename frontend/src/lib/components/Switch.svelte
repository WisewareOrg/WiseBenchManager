<!-- @component A choice of one among a few, all of them in view. -->
<script lang="ts">
  interface Props {
    /** What is chosen. */
    label: string;
    options: string[];
    chosen: string | undefined;
    /** What an option reads; itself by default. */
    words?: (option: string) => string;
    onchoose: (option: string) => void;
  }
  const { label, options, chosen, words = (option) => option, onchoose }: Props = $props();
</script>

<div class="switch" role="group" aria-label={label}>
  {#each options as option (option)}
    <button
      aria-pressed={option === chosen}
      onclick={() => {
        onchoose(option);
      }}
    >
      {words(option)}
    </button>
  {/each}
</div>
