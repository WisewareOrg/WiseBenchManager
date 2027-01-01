<!-- @component The warnings that a build gave, each different one once. -->
<script lang="ts">
  import type { Warning } from '#lib/boundary';
  import Panel from './Panel.svelte';

  const { warnings }: { warnings: Warning[] | null } = $props();
</script>

<Panel title="Warnings">
  {#if !warnings}
    <p class="missing">Not recorded</p>
  {:else if warnings.length === 0}
    <p class="missing">None.</p>
  {:else}
    <ul class="list" aria-label="Warnings">
      {#each warnings as { text, count } (text)}
        <li class="row warning">
          <span>{text}</span>
          {#if count > 1}<span class="amount minor">{`${String(count)} times`}</span>{/if}
        </li>
      {/each}
    </ul>
  {/if}
</Panel>
