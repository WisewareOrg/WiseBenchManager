<!-- @component A test run that is over: how many of its tests passed, the time of each, and all of them in the
order they ran. -->
<script lang="ts">
  import type { ResultOutcome, Run, TestRun } from '#lib/boundary';
  import { duration } from '#lib/format';
  import type { Named } from '#lib/names';
  import { fails } from '#lib/results';
  import Commit from './Commit.svelte';
  import Gauge from './Gauge.svelte';
  import Panel from './Panel.svelte';
  import ResultBars from './ResultBars.svelte';
  import ResultList from './ResultList.svelte';
  import StandsOut from './StandsOut.svelte';
  import Verdict from './Verdict.svelte';

  interface Props {
    run: Run;
    of: Named;
    tests: TestRun;
    now: number;
    /** The key of the result that is open; empty for none. */
    open: string;
    onpress: (key: string) => void;
    /** Opens a result that is pressed elsewhere than in the list. */
    onfind: (key: string) => void;
    folded: boolean;
    onfold: (folded: boolean) => void;
  }
  const { run, of, tests, now, open, onpress, onfind, folded, onfold }: Props = $props();

  const results = $derived(tests.results ?? []);
  const failed = $derived(results.filter(fails));
  const count = (outcome: ResultOutcome): number => results.filter((result) => result.outcome === outcome).length;
  const carriedOut = $derived(count('passed') + failed.length);
  /** What keeps a share of passes from being told; empty when nothing does. */
  const gap = $derived.by(() => {
    if (tests.total === null) return 'number of tests not recorded';
    const lacking = tests.total - results.length;
    if (lacking > 0) return `${String(lacking)} of ${String(tests.total)} tests not recorded`;
    return carriedOut === 0 ? 'none carried out' : '';
  });
</script>

{#snippet verdict()}
  {#if tests.state === 'failed' && failed.length === 0}
    <StandsOut look="red" class="chip">broke down</StandsOut>
  {:else}
    <Verdict failed={failed.length} otherwise={gap ? '' : 'none failed'} />
  {/if}
  {#if count('skipped') > 0}<span>{`${String(count('skipped'))} skipped`}</span>{/if}
{/snippet}

<Panel title={`${of.name} ${of.machine}`} columns={7} {folded} {onfold}>
  {#snippet heading()}
    <span>{of.name}</span>
    <span class="of">{of.machine}</span>
  {/snippet}
  {#snippet figure()}
    <Commit commit={tests.commit} />
    <span>{duration(tests.durationMs)}</span>
  {/snippet}
  {#if results.length > 0}
    <div class="pair">
      {#if gap}
        <div class="card gauge"><span>{gap}</span>{@render verdict()}</div>
      {:else}
        <Gauge
          share={count('passed') / carriedOut}
          figure={`${String(count('passed'))} of ${String(carriedOut)}`}
          colour="ok"
        >
          {@render verdict()}
        </Gauge>
      {/if}
      <div class="card"><ResultBars {results} total={null} {now} onpress={onfind} /></div>
    </div>
    <ResultList {run} {tests} {results} {now} {open} {onpress} />
  {:else}
    <p class="missing">Not recorded</p>
    {#if tests.state === 'failed'}{@render verdict()}{/if}
  {/if}
</Panel>
