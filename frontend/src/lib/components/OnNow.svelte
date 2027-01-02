<!-- @component The test that is on, whose row opens to what it prints. It stays open when the next test begins. -->
<script lang="ts">
  import type { Result, Run, TestRun } from '#lib/boundary';
  import { duration, since } from '#lib/format';
  import Icon from './Icon.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import TestOutput from './TestOutput.svelte';

  interface Props {
    run: Run;
    tests: TestRun;
    /** Its results so far. */
    results: Result[];
    now: number;
  }
  const { run, tests, results, now }: Props = $props();

  const on = $derived(results.filter(({ outcome }) => outcome === 'running'));
  /** The log has counted the tests and named none. */
  const nameless = $derived(tests.total !== null && results.length === 0);
  let open = $state(false);
</script>

{#if on.length > 0}
  <ul aria-label="Test on now">
    {#each on as result, i (i)}
      <li>
        <button class="row opens on-now" aria-expanded={open} onclick={() => (open = !open)}>
          <ResultLabel {result} />
          <span class="amount">{duration(since(result.startedAt, now))}</span>
          <Icon name="open" />
        </button>
        {#if open}
          {#key result.test}
            <TestOutput job={run.job} run={run.run} part={tests.part} printed={tests.printed} />
          {/key}
        {/if}
      </li>
    {/each}
  </ul>
{:else}
  <p class="minor">{nameless ? 'The log does not tell which test printed what.' : 'Between tests'}</p>
{/if}
