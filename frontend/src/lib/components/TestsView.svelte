<!-- @component A test run, whether it goes on or is over. One of its tests can be open: it is pressed in the list of
them, or found there from its bar or from a value that it measured. -->
<script lang="ts">
  import { onMount, tick } from 'svelte';
  import type { Run, TestRun } from '#lib/boundary';
  import type { Named } from '#lib/names';
  import { fails, inOrder } from '#lib/results';
  import { pressed } from '#lib/rows';
  import LimitsPanel from './LimitsPanel.svelte';
  import OutcomePanel from './OutcomePanel.svelte';
  import PartPanel from './PartPanel.svelte';
  import ResultsPanel from './ResultsPanel.svelte';

  interface Props {
    run: Run;
    of: Named;
    tests: TestRun;
    /** The test to open at first, where it first failed if it ran more than once; empty for none. */
    test: string;
    now: number;
  }
  const { run, of, tests, test, now }: Props = $props();

  /** The key of the result that is open; empty for none. */
  let open = $state('');
  let folded = $state(false);
  let view: HTMLElement;

  const press = (key: string): void => {
    open = pressed(open, key);
  };

  /** Opens a result and goes to it. */
  async function find(key: string): Promise<void> {
    open = key;
    folded = false;
    await tick();
    const row = view.querySelector(`[data-key="${CSS.escape(key)}"]`);
    row?.scrollIntoView({ block: 'nearest' });
    row?.querySelector('button')?.focus({ preventScroll: true });
  }
  onMount(() => {
    const failed = inOrder(tests.results ?? []).find(({ result }) => result.test === test && fails(result));
    const key = failed?.key ?? test;
    if (key) void find(key);
  });
</script>

<div class="group" bind:this={view}>
  {#if tests.state !== 'running'}
    <OutcomePanel
      {run}
      {of}
      {tests}
      {now}
      {open}
      onpress={press}
      onfind={find}
      {folded}
      onfold={(shut: boolean) => (folded = shut)}
    />
    <LimitsPanel {tests} onpress={find} />
  {:else if tests.results}
    <ResultsPanel {run} {of} {tests} results={tests.results} {now} {open} onpress={press} onfind={find} />
  {:else}
    <PartPanel {of} {now}><p class="missing">Not recorded</p></PartPanel>
  {/if}
</div>
