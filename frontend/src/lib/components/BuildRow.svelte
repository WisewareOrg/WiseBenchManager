<!-- @component A past build, which leads to its run; or a run that failed before a build of it began. One with failed
steps opens to them and their reasons. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { BuildRow } from '#lib/boundary';
  import { duration, moment } from '#lib/format';
  import { runPage } from '#lib/paths';
  import Commit from './Commit.svelte';
  import FailedSteps from './FailedSteps.svelte';
  import Icon from './Icon.svelte';
  import Mark from './Mark.svelte';
  import PastRun from './PastRun.svelte';

  interface Props {
    row: BuildRow;
    open: boolean;
    onpress: () => void;
  }
  const { row, open, onpress }: Props = $props();
  const { job, run, part, state, inside, label, rebuilt, failures } = $derived(row);

  const page = $derived(runPage(job, run, ...(part === null ? [] : [part])));
  const pieces = $derived.by(() => {
    if (rebuilt === null) return 'not recorded';
    if (rebuilt === 0) return 'none';
    return `${String(rebuilt)} ${rebuilt === 1 ? 'piece' : 'pieces'}`;
  });
</script>

{#snippet cells()}
  <Mark {state} />
  <PastRun {job} {run} {state} page={failures.length > 0 ? undefined : page} />
  <span class="what">
    <span class="wide cut"><Commit commit={row.commit} brief /></span>
    {#if inside !== null}<span class="during second">{`${String(label)}, during tests`}</span>{/if}
  </span>
  {#if part === null}
    <span class="early second">Ended before its first build</span>
  {:else}
    <span>{duration(row.durationMs)}</span>
    <span class="wide">{pieces}</span>
  {/if}
  <time class="wide minor">{moment(row.startedAt)}</time>
{/snippet}

<li>
  {#if failures.length === 0}
    <div class="row cells of-builds">{@render cells()}</div>
  {:else}
    <button class="row cells opens of-builds" aria-expanded={open} onclick={onpress}>
      {@render cells()}
      <Icon name="open" />
    </button>
    {#if open}
      <div class="card">
        <FailedSteps {failures} />
        <div class="facts"><a class="button" href={resolve(page)}>Open the run</a></div>
      </div>
    {/if}
  {/if}
</li>
