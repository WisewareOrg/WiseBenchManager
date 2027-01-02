<!-- @component The tests by how often they pass, the least reliable first, each with its file and how its latest runs
ended. A row opens to every run of the test. -->
<script lang="ts">
  import type { Reliability } from '#lib/boundary';
  import { count, share } from '#lib/format';
  import { runAt, testFile } from '#lib/names';
  import { meaningsOf } from '#lib/results';
  import { pressed } from '#lib/rows';
  import Icon from './Icon.svelte';
  import Key from './Key.svelte';
  import OutcomeCell from './OutcomeCell.svelte';
  import Panel from './Panel.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import TestDetail from './TestDetail.svelte';

  interface Props {
    project: string;
    machine: string;
    tests: Reliability[];
    deep: boolean;
    ondeep: () => void;
  }
  const { project, machine, tests, deep, ondeep }: Props = $props();

  /** How many tests are shown at first. */
  const FIRST = 8;
  /** The test whose row is open; empty for none. */
  let open = $state('');

  const shown = $derived(deep ? tests : tests.slice(0, FIRST));
  const meanings = $derived(meaningsOf(shown.flatMap(({ latest }) => latest)));
</script>

<Panel title="Least reliable tests" {deep} ondeep={tests.length > FIRST ? ondeep : undefined}>
  {#if tests.length > 0}
    <div>
      <div class="row cells heads of-tests">
        <span>Test</span><span>Passed</span><span>Results, newest last</span>
      </div>
      <ul class="opening" aria-label="Tests">
        {#each shown as result (result.test)}
          <li>
            <button
              class="row cells opens of-tests"
              aria-expanded={result.test === open}
              onclick={() => (open = pressed(open, result.test))}
            >
              <span class="value-name">
                <ResultLabel {result} />
                <span class="minor cut" title={result.test}>{testFile(result.test)}</span>
              </span>
              <span>{share(result.passes, result.runs)}</span>
              <span class="strip">
                {#each result.latest as run (`${run.job} ${run.run}`)}
                  <OutcomeCell outcome={run.outcome} says={`${runAt(run)}, ${run.outcome}`} />
                {/each}
              </span>
              <Icon name="open" />
            </button>
            {#if result.test === open}<TestDetail {project} {machine} {result} />{/if}
          </li>
        {/each}
      </ul>
      {#if tests.length > shown.length}
        <p class="row minor">{`and ${count(tests.length - shown.length)} more`}</p>
      {/if}
      <Key {meanings} />
    </div>
  {:else}
    <p class="missing">Every test was skipped.</p>
  {/if}
</Panel>
