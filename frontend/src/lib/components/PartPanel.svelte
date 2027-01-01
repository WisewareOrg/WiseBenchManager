<!-- @component The panel of a part that runs: which one it is, for how long it has run, and what it is at. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { Run } from '#lib/boundary';
  import { duration, silence, since } from '#lib/format';
  import { type Named, runName } from '#lib/names';
  import type { View } from '#lib/view.svelte';
  import Commit from './Commit.svelte';
  import Panel from './Panel.svelte';
  import RunName from './RunName.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    of: Named;
    now: number;
    columns: number;
    /** On the page of its own run: it says its commit and not the run, and shows all. */
    whole: boolean;
    deep: boolean;
    view: View;
    children: Snippet;
  }
  const { run, of, now, columns, whole, deep, view, children }: Props = $props();
  const during = $derived(of.during && `, during ${of.during}`);
  const title = $derived(`${of.name} ${of.machine}${whole ? '' : `, ${runName(run.job, run.run)}`}${during}`);
</script>

<Panel {title} {columns} {deep} {view}>
  {#snippet heading()}
    <span>{of.name}</span>
    {#if whole}
      <span class="of">{`${of.machine}${during}`}</span>
    {:else}
      <span class="of">{`${of.machine},`}</span>
      <span class="of run-of"><RunName job={run.job} run={run.run} />{during}</span>
    {/if}
  {/snippet}
  {#snippet figure()}
    {#if whole}<Commit commit={of.part.commit} />{/if}
    {#if of.part.silent}
      <StandsOut look="yellow" class="chip">{`silent for ${silence(since(of.part.lastOutputAt, now))}`}</StandsOut>
    {/if}
    <span>{`running ${duration(since(of.part.startedAt, now))}`}</span>
  {/snippet}
  {@render children()}
</Panel>
