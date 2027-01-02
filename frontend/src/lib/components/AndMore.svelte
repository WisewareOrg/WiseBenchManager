<!-- @component How many rows a list holds beyond those that it shows; nothing when it shows them all. -->
<script lang="ts">
  import { count } from '#lib/format';

  const { all, shown }: { all: number; shown: number } = $props();
</script>

{#if all > shown}<p class="row minor">{`and ${count(all - shown)} more`}</p>{/if}
