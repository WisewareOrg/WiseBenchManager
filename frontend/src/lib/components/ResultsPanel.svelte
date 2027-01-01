<!-- @component A test run that runs: how far it is, the test that is on, the time of each, and the results so far with the
failures first. -->
<script lang="ts">
  import type { Result, TestRun } from '#lib/boundary';
  import { duration, since } from '#lib/format';
  import type { Named } from '#lib/names';
  import { done, fails, progress } from '#lib/results';
  import Gauge from './Gauge.svelte';
  import PartPanel from './PartPanel.svelte';
  import ResultBars from './ResultBars.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import ResultRow from './ResultRow.svelte';
  import Verdict from './Verdict.svelte';

  interface Props {
    of: Named;
    tests: TestRun;
    /** Its results so far. */
    results: Result[];
    now: number;
  }
  const { of, tests, results, now }: Props = $props();

  const on = $derived(results.filter(({ outcome }) => outcome === 'running'));
  const failed = $derived(results.filter(fails));
  /** The failures as the server gives them, and then the newest. */
  const over = $derived([
    ...failed,
    ...results.filter((r) => !fails(r) && r.outcome !== 'running').sort((a, b) => b.order - a.order),
  ]);
</script>

<PartPanel {of} {now}>
  <div class="pair">
    {#if tests.total}
      <Gauge share={done(results) / tests.total} figure={progress(tests)} colour="live">
        <Verdict failed={failed.length} otherwise="none failed" />
      </Gauge>
    {:else}
      <div class="card gauge"><b>{progress(tests)}</b><Verdict failed={failed.length} otherwise="none failed" /></div>
    {/if}
    <div class="card">
      <p class="caption">On now</p>
      {#if on.length > 0}
        <ul aria-label="Test on now">
          {#each on as result (result.order)}
            <li class="measured">
              <ResultLabel {result} />
              <span class="amount">{duration(since(result.startedAt, now))}</span>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="minor">Between tests</p>
      {/if}
      <ResultBars {results} total={tests.total} {now} />
    </div>
  </div>
  {#if over.length > 0}
    <ul class="list" aria-label="Results">
      {#each over as result (result.order)}
        <ResultRow {result} {now} />
      {/each}
    </ul>
  {/if}
</PartPanel>
