<!-- @component A test run that runs: how far it is, the test that is on, the time of each, and the tests so far in the order
they ran. -->
<script lang="ts">
  import type { Result, Run, TestRun } from '#lib/boundary';
  import { duration, since } from '#lib/format';
  import type { Named } from '#lib/names';
  import { done, fails, progress } from '#lib/results';
  import Gauge from './Gauge.svelte';
  import PartPanel from './PartPanel.svelte';
  import ResultBars from './ResultBars.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import ResultList from './ResultList.svelte';
  import Verdict from './Verdict.svelte';

  interface Props {
    run: Run;
    of: Named;
    tests: TestRun;
    /** Its results so far. */
    results: Result[];
    now: number;
    /** The test that is open; empty for none. */
    open: string;
    onpress: (test: string) => void;
    /** Opens a test that is pressed elsewhere than in the list. */
    onfind: (test: string) => void;
  }
  const { run, of, tests, results, now, open, onpress, onfind }: Props = $props();

  const on = $derived(results.filter(({ outcome }) => outcome === 'running'));
  const failed = $derived(results.filter(fails));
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
      <ResultBars {results} total={tests.total} {now} onpress={onfind} />
    </div>
  </div>
  {#if results.length > 0}<ResultList {run} {tests} {results} {now} {open} {onpress} />{/if}
</PartPanel>
