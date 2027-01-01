<!-- @component Every test of a test run in the order they ran, each of which opens. -->
<script lang="ts">
  import type { Result, Run, TestRun } from '#lib/boundary';
  import { inOrder } from '#lib/results';
  import ResultRow from './ResultRow.svelte';

  interface Props {
    run: Run;
    tests: TestRun;
    /** Its results so far. */
    results: Result[];
    now: number;
    /** The test that is open; empty for none. */
    open: string;
    onpress: (test: string) => void;
  }
  const { run, tests, results, now, open, onpress }: Props = $props();

  const all = $derived(tests.total ?? results.length);
  /** Where tests of a past test run are missing, one that nobody saw start can have been anywhere among them. */
  const placed = (result: Result): boolean =>
    tests.state === 'running' || results.length >= all || result.startedAt !== null;
</script>

<ul class="list opening" aria-label="Results">
  {#each inOrder(results) as result, i (result.test)}
    <ResultRow
      {run}
      {result}
      place={placed(result) ? i + 1 : null}
      total={all}
      {now}
      open={result.test === open}
      onpress={() => {
        onpress(result.test);
      }}
    />
  {/each}
</ul>
