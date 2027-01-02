<!-- @component A measured value in a list. It opens to its limits and to what it was in every past run. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { Limit, Margin } from '#lib/boundary';
  import Icon from './Icon.svelte';
  import ValueDetail from './ValueDetail.svelte';
  import ValueName from './ValueName.svelte';

  interface Props {
    project: string;
    machine: string;
    margin: Margin;
    /** What the value is called in the list. */
    name: string;
    /** The limits that the row is about. */
    limits: Limit[];
    /** The columns that it has. */
    columns: 'of-room' | 'of-zero';
    open: boolean;
    onpress: () => void;
    /** What stands beside the name. */
    children: Snippet;
  }
  const { project, machine, margin, name, limits, columns, open, onpress, children }: Props = $props();
</script>

<li>
  <button class={['row cells opens', columns]} aria-expanded={open} onclick={onpress}>
    <ValueName {margin} {name} {limits} />
    {@render children()}
    <Icon name="open" />
  </button>
  {#if open}<ValueDetail {project} {machine} {margin} />{/if}
</li>
