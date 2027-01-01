<!-- @component A test run that is over: how many of its tests passed, the time of each, every failure with its reason, and
the rest on demand. -->
<script lang="ts">
  import type { ResultOutcome, TestRun } from '#lib/boundary';
  import { duration } from '#lib/format';
  import type { Named } from '#lib/names';
  import { fails } from '#lib/results';
  import Commit from './Commit.svelte';
  import Gauge from './Gauge.svelte';
  import Panel from './Panel.svelte';
  import ResultBars from './ResultBars.svelte';
  import ResultRow from './ResultRow.svelte';
  import StandsOut from './StandsOut.svelte';
  import Verdict from './Verdict.svelte';

  const { of, tests }: { of: Named; tests: TestRun } = $props();

  const results = $derived(tests.results ?? []);
  const failed = $derived(results.filter(fails));
  const rest = $derived(results.filter((result) => !fails(result)));
  const count = (outcome: ResultOutcome): number => results.filter((result) => result.outcome === outcome).length;
  const carriedOut = $derived(count('passed') + failed.length);
  /** What keeps a share of passes from being told; empty when nothing does. */
  const gap = $derived.by(() => {
    if (tests.total === null) return 'number of tests not recorded';
    const lacking = tests.total - results.length;
    if (lacking > 0) return `${String(lacking)} of ${String(tests.total)} tests not recorded`;
    return carriedOut === 0 ? 'none carried out' : '';
  });
  const others = $derived(
    (['passed', 'skipped', 'unfinished'] as const)
      .filter((outcome) => count(outcome) > 0)
      .map((outcome) => `${String(count(outcome))} ${outcome}`)
      .join(', '),
  );
  let open = $state(false);
</script>

{#snippet verdict()}
  {#if tests.state === 'failed' && failed.length === 0}
    <StandsOut look="red" class="chip">broke down</StandsOut>
  {:else}
    <Verdict failed={failed.length} otherwise={gap ? '' : 'none failed'} />
  {/if}
  {#if count('skipped') > 0}<span>{`${String(count('skipped'))} skipped`}</span>{/if}
{/snippet}

<Panel title={`${of.name} ${of.machine}`} columns={7}>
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
      <div class="card"><ResultBars {results} total={null} now={0} /></div>
    </div>
    {#if failed.length > 0}
      <ul class="list" aria-label="Results">
        {#each failed as result (result.order)}<ResultRow {result} now={0} />{/each}
      </ul>
    {/if}
    {#if others}
      <div>
        <button class="row opens" aria-expanded={open} onclick={() => (open = !open)}>
          <svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 5.5l5 5 5-5" /></svg>
          <span>{others}</span>
        </button>
        {#if open}
          <ul class="list" aria-label="Results">
            {#each rest as result (result.order)}<ResultRow {result} now={0} />{/each}
          </ul>
        {/if}
      </div>
    {/if}
  {:else}
    <p class="missing">Not recorded</p>
    {#if tests.state === 'failed'}{@render verdict()}{/if}
  {/if}
</Panel>
