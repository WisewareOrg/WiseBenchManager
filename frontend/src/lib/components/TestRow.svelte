<!-- @component A past test run, which leads to its run. One with failures opens to them and their reasons. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { TestRow } from '#lib/boundary';
  import { duration, moment } from '#lib/format';
  import { testFile } from '#lib/names';
  import { runPage, testPage } from '#lib/paths';
  import { fails, OUTCOMES } from '#lib/results';
  import Icon from './Icon.svelte';
  import Mark from './Mark.svelte';
  import OutcomeBars from './OutcomeBars.svelte';
  import PastRun from './PastRun.svelte';
  import Reason from './Reason.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import StandsOut from './StandsOut.svelte';
  import TestCount from './TestCount.svelte';

  interface Props {
    row: TestRow;
    open: boolean;
    onpress: () => void;
  }
  const { row, open, onpress }: Props = $props();
  const { job, run, part, state, label, strip, failures } = $derived(row);

  const page = $derived(runPage(job, run, part));
  const passed = $derived(strip?.filter(({ outcome }) => outcome === 'passed').length ?? null);
  const failed = $derived(strip?.filter(fails).length ?? 0);
  /** How many tests ended in each way: "2 passed, 1 failed". */
  const says = $derived(
    [...new Set(Object.values(OUTCOMES))]
      .map(({ word }) => ({ word, tests: strip?.filter(({ outcome }) => OUTCOMES[outcome].word === word).length ?? 0 }))
      .filter(({ tests }) => tests > 0)
      .map(({ word, tests }) => `${String(tests)} ${word}`)
      .join(', '),
  );
</script>

{#snippet cells()}
  <Mark {state} />
  <PastRun {job} {run} {state} page={failures.length > 0 ? undefined : page} />
  <span class="set cut" title={label}>{label}</span>
  <span class="times">
    {#if strip}<OutcomeBars title={says} bars={strip} whole />{/if}
  </span>
  <span><TestCount {passed} {failed} broken={strip && state === 'failed' ? 'broke down' : ''} /></span>
  <span class="roomy">{duration(row.durationMs)}</span>
  <time class="wide minor">{moment(row.startedAt)}</time>
{/snippet}

<li>
  {#if failures.length === 0}
    <div class="row cells of-testruns">{@render cells()}</div>
  {:else}
    <button class="row cells opens of-testruns" aria-expanded={open} onclick={onpress}>
      {@render cells()}
      <Icon name="open" />
    </button>
    {#if open}
      <div class="card">
        <ul class="list" aria-label="Failures">
          {#each failures as failure, i (i)}
            <StandsOut as="li" look="red" class="row result">
              <a class="of-run" href={resolve(testPage(job, run, part, failure.test))}>
                <ResultLabel result={failure} />
              </a>
              <span class="file" title={failure.test}>{testFile(failure.test)}</span>
              <Reason text={failure.reason ?? 'reason not recorded'} />
            </StandsOut>
          {/each}
        </ul>
        <div class="facts"><a class="button" href={resolve(page)}>Open the run</a></div>
      </div>
    {/if}
  {/if}
</li>
