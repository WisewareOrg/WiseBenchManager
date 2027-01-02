<!-- @component A test run, whether it goes on or is over. One of its tests can be open: it is pressed in the list of
them, or found there from its bar or from a value that it measured. -->
<script lang="ts">
  import { onMount, tick } from 'svelte';
  import type { Run, TestRun } from '#lib/boundary';
  import { pressed } from '#lib/builds';
  import type { Named } from '#lib/names';
  import LimitsPanel from './LimitsPanel.svelte';
  import OutcomePanel from './OutcomePanel.svelte';
  import PartPanel from './PartPanel.svelte';
  import ResultsPanel from './ResultsPanel.svelte';

  interface Props {
    run: Run;
    of: Named;
    tests: TestRun;
    /** The test to open at first; empty for none. */
    test: string;
    now: number;
  }
  const { run, of, tests, test, now }: Props = $props();

  /** The test that is open; empty for none. */
  let open = $state('');
  let folded = $state(false);
  let view: HTMLElement;

  const press = (test: string): void => {
    open = pressed(open, test);
  };

  /** Opens a test and goes to it. */
  async function find(test: string): Promise<void> {
    open = test;
    folded = false;
    await tick();
    const row = view.querySelector(`[data-test="${CSS.escape(test)}"]`);
    row?.scrollIntoView({ block: 'nearest' });
    row?.querySelector('button')?.focus({ preventScroll: true });
  }
  onMount(() => {
    if (test) void find(test);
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
