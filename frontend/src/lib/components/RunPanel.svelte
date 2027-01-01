<!-- @component An unfinished run: a row for each kind of machine, with its builds and test runs in the order they run. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import { duration, since } from '#lib/format';
  import { lanes, runName, shortCommit } from '#lib/names';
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
</script>

<Panel title={runName(run.job, run.run)} bare={rows.length === 0}>
  {#snippet heading()}<RunName job={run.job} run={run.run} />{/snippet}
  {#snippet figure()}
    <span>commit <span class="mono">{shortCommit(run.commit)}</span></span>
    <span>{unread ? `Cannot be read: ${unread}` : `running ${duration(since(run.startedAt, now))}`}</span>
  {/snippet}
  {#each rows as { machine, parts } (machine)}
    <div class="lane">
      <h3>{machine}</h3>
      <ul aria-label={machine}>
        {#each parts as part (part.part.part)}
          <PartTile {run} of={part} {now} />
        {/each}
      </ul>
    </div>
  {/each}
</Panel>
