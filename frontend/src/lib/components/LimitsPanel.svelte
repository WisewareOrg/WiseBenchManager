<!-- @component What a test run measured, each value with the test that did, what is left to its limits and the requirement
behind each. A press leads to the test. -->
<script lang="ts">
  import type { TestRun } from '#lib/boundary';
  import { amount, limitMeanings, thinnestFirst } from '#lib/values';
  import Key from './Key.svelte';
  import LimitWords from './LimitWords.svelte';
  import Panel from './Panel.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import RoomLeft from './RoomLeft.svelte';

  interface Props {
    tests: TestRun;
    /** Hears of a test one of whose values is pressed. */
    onpress: (test: string) => void;
  }
  const { tests, onpress }: Props = $props();

  const values = $derived(
    thinnestFirst((tests.results ?? []).flatMap((result) => result.values.map((value) => ({ ...value, result })))),
  );
</script>

<Panel title="Room left to each limit" columns={5}>
  {#if values.length > 0}
    <ul class="list opening" aria-label="Measured values">
      {#each values as value, i (i)}
        <li>
          <button
            class="row value opens"
            onclick={() => {
              onpress(value.result.test);
            }}
          >
            <span class="name">
              <span>{value.name}</span>
              <ResultLabel result={value.result} beside={value.limits.map(({ requirement }) => requirement)} />
            </span>
            <span class="figure-of">{amount(value.value, value.unit)}</span>
            <RoomLeft {value} />
            {#each value.limits as limit (limit.kind)}
              <span class="limit"><LimitWords {limit} unit={value.unit} /></span>
            {:else}
              <span class="limit minor">limit not recorded</span>
            {/each}
          </button>
        </li>
      {/each}
    </ul>
    <Key meanings={limitMeanings(values)} />
  {:else}
    <p class="missing">Not recorded</p>
  {/if}
</Panel>
