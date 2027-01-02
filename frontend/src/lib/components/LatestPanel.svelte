<!-- @component The latest result of each set of tests, with the run it is of. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { LatestResult } from '#lib/boundary';
  import { moment } from '#lib/format';
  import { runPage } from '#lib/paths';
  import Mark from './Mark.svelte';
  import Panel from './Panel.svelte';
  import RunName from './RunName.svelte';
  import TestCount from './TestCount.svelte';

  interface Props {
    /** Null when they cannot be read. */
    results: LatestResult[] | null;
  }
  const { results }: Props = $props();
</script>

<Panel title="Latest results">
  {#if results && results.length > 0}
    <ul class="latest" aria-label="Latest results">
      {#each results as { label, job, run, part, at, state, passed, failed } (label)}
        <li class="card">
          <div class="measured">
            <Mark {state} />
            <b class="cut" title={label}>{label}</b>
            <span class="amount"><TestCount {passed} {failed} broken={state === 'failed' ? 'failed' : ''} /></span>
          </div>
          <div class="facts">
            <a class="of-run" href={resolve(runPage(job, run, part))}><RunName {job} {run} /></a>
            <time class="minor">{moment(at)}</time>
          </div>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="missing">{results ? 'None yet.' : 'These figures cannot be read.'}</p>
  {/if}
</Panel>
