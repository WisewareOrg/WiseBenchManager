<!-- @component An unfinished run: a row for each kind of machine, with its builds and test runs in the order they run.
While it cannot be read, its times stand still. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { Run } from '#lib/boundary';
  import { duration, since } from '#lib/format';
  import { lanes, runName } from '#lib/names';
  import { livePage } from '#lib/paths';
  import Commit from './Commit.svelte';
  import Panel from './Panel.svelte';
  import PartTile from './PartTile.svelte';
  import RunName from './RunName.svelte';

  interface Props {
    run: Run;
    /** Why it cannot be read at present; empty while it can. */
    unread: string;
    now: number;
  }
  const { run, unread, now }: Props = $props();
  const rows = $derived(lanes(run));

  /** The time that what is shown of the run is of. */
  let read = $state(0);
  $effect.pre(() => {
    if (read === 0 || !unread) read = now;
  });
</script>

<div class={['group', { still: unread }]}>
  <Panel title={runName(run.job, run.run)} bare={rows.length === 0}>
    {#snippet heading()}<RunName job={run.job} run={run.run} />{/snippet}
    {#snippet figure()}
      <Commit commit={run.commit} brief />
      <span>{unread ? `Cannot be read: ${unread}` : `running ${duration(since(run.startedAt, read))}`}</span>
      <a class="button" href={resolve(livePage(run.job, run.run))}>Open the run</a>
    {/snippet}
    {#each rows as { machine, parts } (machine)}
      <div class="lane">
        <h3>{machine}</h3>
        <ul aria-label={machine}>
          {#each parts as part (part.part.part)}
            <PartTile {run} of={part} now={read} />
          {/each}
        </ul>
      </div>
    {/each}
  </Panel>
</div>
