<!-- @component What can be shown of something, one at a time, each with an address of its own. -->
<script lang="ts">
  import { resolve } from '$app/paths';

  interface Props {
    label: string;
    tabs: Array<{ name: string; page: string; open: boolean; count?: number | undefined }>;
  }
  const { label, tabs }: Props = $props();
</script>

<nav class="tabs" aria-label={label} data-sveltekit-reset="false">
  {#each tabs as { name, page, open, count } (name)}
    <a href={resolve(page)} aria-current={open ? 'true' : undefined}>
      {name}{#if count}<span class="minor">{` ${String(count)}`}</span>{/if}
    </a>
  {/each}
</nav>
