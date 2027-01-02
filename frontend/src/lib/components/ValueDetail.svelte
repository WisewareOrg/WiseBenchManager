<!-- @component A measured value in full: its limits, and what it was in every past run. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { ask } from '#lib/ask';
  import { getTest, type Margin } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';
  import { runPage } from '#lib/paths';
  import LimitWords from './LimitWords.svelte';
  import ValueGraph from './ValueGraph.svelte';

  const { project, machine, margin }: { project: string; machine: string; margin: Margin } = $props();
  const live = getLive();

  const test = $derived(margin.test);
  const value = $derived(margin.value);
  const answer = live.ask(() => ask(getTest(project, machine, test)));
  const history = $derived(answer.latest);
</script>

<div class="card">
  <ul aria-label="Limits">
    {#each value.limits as limit (limit.kind)}
      <li class="limit"><LimitWords {limit} unit={value.unit} /></li>
    {/each}
  </ul>
  <p class="caption">In each run</p>
  {#if history === null}
    <p class="missing">This history cannot be read.</p>
  {:else if history}
    {const points = $derived(
      history.values.filter(({ name, unit }) => name === value.name && unit === value.unit).flatMap((of) => of.points),
    )}
    <ValueGraph title={`${value.name} in each run`} {points} />
  {/if}
  <div class="facts"><a class="button" href={resolve(runPage(margin.job, margin.run))}>Open the run</a></div>
</div>
