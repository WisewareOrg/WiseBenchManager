<!-- @component How every test ended in every run, by the set of tests it belongs to. It tells a bad run from a bad test.
Only a test that failed has its name and its file, until all of them are asked for. -->
<script lang="ts">
  import type { Reliability, RunOutcome } from '#lib/boundary';
  import { resultName, runAt } from '#lib/names';
  import { fails, meaningsOf } from '#lib/results';
  import Key from './Key.svelte';
  import OutcomeCell from './OutcomeCell.svelte';
  import Panel from './Panel.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import RunName from './RunName.svelte';

  const { tests }: { tests: Reliability[] } = $props();

  let deep = $state(false);

  const keyOf = ({ job, run }: RunOutcome): string => `${job} ${run}`;
  const all = $derived(tests.flatMap(({ latest }) => latest));
  /** Every run that held one of the tests, in the order they started. */
  const runs = $derived([...new Map(all.map((one) => [keyOf(one), one])).values()].sort((a, b) => a.at - b.at));
  const sets = $derived(
    [...Map.groupBy(tests, ({ label }) => label)].map(([label, own]) => ({
      label,
      rows: own.map((test) => {
        const { words, tag } = resultName(test.name);
        const ended = new Map(test.latest.map((one) => [keyOf(one), one.outcome]));
        return {
          test,
          named: deep || test.latest.some((one) => fails(one)),
          cells: runs.map((run) => {
            const outcome = ended.get(keyOf(run));
            const says = [`${words} ${tag}`.trim(), runAt(run), outcome ?? 'not in this run'].join(', ');
            return { outcome, says };
          }),
        };
      }),
    })),
  );
  const meanings = $derived([
    ...meaningsOf(all),
    ...(tests.some(({ latest }) => latest.length < runs.length) ? [{ word: 'not in this run', colour: 'ground' }] : []),
  ]);
</script>

<Panel title="Every test in every run" folded {deep} ondeep={() => (deep = !deep)}>
  <div class="every" style:--runs={runs.length}>
    <ul class="of-runs" aria-label="Runs">
      {#each runs as run (keyOf(run))}
        <li><RunName job={run.job} run={run.run} /></li>
      {/each}
    </ul>
    {#each sets as { label, rows } (label)}
      <h3>{label}</h3>
      <ul class="of-set" aria-label={label}>
        {#each rows as { test, named, cells } (test.test)}
          <li class={{ named }}>
            {#if named}<ResultLabel result={test} filed />{/if}
            {#each cells as { outcome, says }, i (i)}<OutcomeCell {outcome} {says} />{/each}
          </li>
        {/each}
      </ul>
    {/each}
    <Key {meanings} />
  </div>
</Panel>
