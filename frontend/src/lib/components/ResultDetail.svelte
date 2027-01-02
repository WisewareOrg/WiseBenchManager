<!-- @component A test of a run in full: which one it is, when it ran and how it ended, what it measured, and the way to
its place in the log. -->
<script lang="ts">
  import type { Result, Run } from '#lib/boundary';
  import { clockToTheSecond } from '#lib/format';
  import { logAt, logOf } from '#lib/paths';
  import { timed, timeOf } from '#lib/results';
  import { amount, lookOf } from '#lib/values';
  import LimitWords from './LimitWords.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    result: Result;
    /** Its place among the tests of its test run: "3 of 5"; empty when that is not known. */
    place: string;
    now: number;
  }
  const { run, result, place, now }: Props = $props();

  /** The one that the test recorded, and those behind the limits of its values. */
  const requirements = $derived(
    new Set([result, ...result.values.flatMap(({ limits }) => limits)].flatMap(({ requirement }) => requirement ?? [])),
  );
  const facts = $derived(
    [
      { term: 'Name', says: result.name, mono: true },
      { term: 'File', says: result.file, mono: true },
      { term: 'Requirement', says: [...requirements].join(' ') },
      { term: 'Place', says: place },
      { term: 'Started', says: result.startedAt === null ? 'not recorded' : clockToTheSecond(result.startedAt) },
      { term: 'Took', says: timed(result.outcome) ? timeOf(result, now) : '' },
      { term: 'Outcome', says: result.outcome === 'running' ? 'on now' : result.outcome },
    ].filter(({ says }) => says),
  );
</script>

<div class="card" role="group" aria-label="This test">
  <dl class="about">
    {#each facts as { term, says, mono } (term)}
      <dt class="minor">{term}</dt>
      <dd class={{ mono }}>{says}</dd>
    {/each}
  </dl>
  {#if result.values.length > 0}
    <p class="caption">Measured</p>
    <ul class="list" aria-label="Measured">
      {#each result.values as value, i (i)}
        <li class="row value">
          <span class="name">{value.name}</span>
          <StandsOut look={lookOf(value.standing)} class={{ chip: lookOf(value.standing) }}>
            {amount(value.value, value.unit)}
          </StandsOut>
          {#each value.limits as limit (limit.kind)}
            <span class="limit"><LimitWords {limit} unit={value.unit} /></span>
          {:else}
            <span class="limit minor">limit not recorded</span>
          {/each}
        </li>
      {/each}
    </ul>
  {/if}
  <div class="facts">
    {#if run.log === 'deleted'}
      <span class="second">Jenkins has deleted this log.</span>
    {:else if result.startedAt === null}
      <a class="button" href={logOf(run.job, run.run)} target="_blank" rel="noopener">Open the log</a>
    {:else}
      <a class="button" href={logAt(run.job, run.run, result.test, result.startedAt)} target="_blank" rel="noopener">
        Open the log at this test
      </a>
    {/if}
  </div>
</div>
