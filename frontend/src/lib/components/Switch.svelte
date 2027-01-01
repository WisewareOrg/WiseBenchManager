<!-- @component A choice of one among a few, all of them in view. -->
<script lang="ts">
  interface Props {
    /** What is chosen. */
    label: string;
    options: string[];
    chosen: string | undefined;
    onchoose: (option: string) => void;
  }
  const { label, options, chosen, onchoose }: Props = $props();
</script>

<div class="switch" role="group" aria-label={label}>
  {#each options as option (option)}
    <button
      aria-pressed={option === chosen}
      onclick={() => {
        onchoose(option);
      }}
    >
      {option}
    </button>
  {/each}
</div>
