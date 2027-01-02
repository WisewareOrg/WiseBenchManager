<!-- @component The kinds of machine below a section or a project of the menu. -->
<script lang="ts">
  import type { Kind, Section } from '#lib/frame.svelte';
  import { machineName } from '#lib/names';
  import MenuKind from './MenuKind.svelte';

  interface Props {
    section: Section;
    kinds: Kind[];
    pageOf: (project: string, machine: string) => string;
  }
  const { section, kinds, pageOf }: Props = $props();
</script>

{#each kinds as kind (kind.machine)}
  <MenuKind {section} {kind} label={machineName(kind.machine)} {pageOf} />
{:else}
  <p class="item">None yet</p>
{/each}
