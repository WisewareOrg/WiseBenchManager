<!-- @component The panel of a part that runs: which one it is, for how long it has run, and what it is at. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { Run } from '#lib/boundary';
  import { duration, silence, since } from '#lib/format';
  import { type Named, runName } from '#lib/names';
  import type { View } from '#lib/view.svelte';
  import Panel from './Panel.svelte';
  import RunName from './RunName.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    of: Named;
    now: number;
    columns: number;
    deep: boolean;
    view: View;
    children: Snippet;
  }
  const { run, of, now, columns, deep, view, children }: Props = $props();
  const during = $derived(of.during && `, during ${of.during}`);
</script>

<Panel title={`${of.name} ${of.machine}, ${runName(run.job, run.run)}${during}`} {columns} {deep} {view}>
  {#snippet heading()}
    <span>{of.name}</span>
    <span class="of">{`${of.machine},`}</span>
    <span class="of run-of"><RunName job={run.job} run={run.run} />{during}</span>
  {/snippet}
  {#snippet figure()}
    {#if of.part.silent}
      <StandsOut look="yellow" class="chip">{`silent for ${silence(since(of.part.lastOutputAt, now))}`}</StandsOut>
    {/if}
    <span>{`running ${duration(since(of.part.startedAt, now))}`}</span>
  {/snippet}
  {@render children()}
</Panel>
