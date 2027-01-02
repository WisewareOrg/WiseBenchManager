<!-- @component What goes on: each unfinished run with its parts, the queue, the machines, and what the caches hold. -->
<script lang="ts">
  import type { Health, Now, Run } from '#lib/boundary';
  import { runName } from '#lib/names';
  import CachesPanel from './CachesPanel.svelte';
  import KeptImagesPanel from './KeptImagesPanel.svelte';
  import MachinesPanel from './MachinesPanel.svelte';
  import Panel from './Panel.svelte';
  import QueuePanel from './QueuePanel.svelte';
  import UnfinishedRun from './UnfinishedRun.svelte';

  interface Props {
    now: Now;
    /** The time that it is of. */
    time: number;
    jenkins: Health;
  }
  const { now, time, jenkins }: Props = $props();

  const neverRead = $derived(!jenkins.ok && jenkins.at === null);
  const same = (a: { job: string; run: string }, b: { job: string; run: string }): boolean =>
    a.job === b.job && a.run === b.run;
  /** Why a run cannot be read at present; empty while it can. */
  const troubleOf = (run: Run): string =>
    now.unread
      .filter((other) => same(other, run))
      .map(({ error }) => error)
      .join('');
  /** The runs that have not been read even once. */
  const nameless = $derived(now.unread.filter((other) => !now.runs.some((run) => same(run, other))));
</script>

{#each now.runs as run (`${run.job} ${run.run}`)}
  <UnfinishedRun {run} unread={troubleOf(run)} now={time} />
{/each}
{#each nameless as { job, run, error } (`${job} ${run}`)}
  <Panel title={runName(job, run)} bare>
    {#snippet figure()}{`Cannot be read: ${error}`}{/snippet}
  </Panel>
{/each}
{#if now.queued.length > 0}
  <QueuePanel queued={now.queued} />
{/if}
{#if now.runs.length + nameless.length + now.queued.length === 0}
  <Panel title="Running and waiting">
    <p class="missing">{neverRead ? 'Not read' : 'Nothing is running or waiting.'}</p>
  </Panel>
{/if}
<MachinesPanel machines={now.machines} runs={now.runs} />
<CachesPanel caches={now.caches} />
<KeptImagesPanel images={now.images} readAt={jenkins.at} />
