<!-- @component The past test runs of a project on one kind of machine: the latest result of each set of tests, and all of
them one by one. -->
<script lang="ts">
  import { ask, askPages, type Rows } from '#lib/ask';
  import { getLatest, getTests, type TestRow } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';
  import LatestPanel from './LatestPanel.svelte';
  import Loading from './Loading.svelte';
  import Panel from './Panel.svelte';
  import TestsPanel from './TestsPanel.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();

  let pages = $state(1);
  const newest = live.ask(() => ask(getLatest(project, machine)));
  const list = live.ask((last: Rows<TestRow> | null | undefined) =>
    askPages((before) => getTests(project, machine, before), pages, last),
  );
  const results = $derived(newest.latest);
  const tests = $derived(list.latest);
</script>

<div class="panels">
  {#if results === undefined}<Loading />{:else}<LatestPanel {results} />{/if}
  {#if tests}
    <TestsPanel rows={tests.rows} onmore={tests.next === null ? undefined : () => pages++} />
  {:else if tests === null}
    <Panel title="Tests, run by run"><p class="missing">These tests cannot be read.</p></Panel>
  {:else}
    <Loading />
  {/if}
</div>
