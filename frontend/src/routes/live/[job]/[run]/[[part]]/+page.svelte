<!-- @component An unfinished run, kept current to its end and beyond. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import Loading from '#lib/components/Loading.svelte';
  import RunView from '#lib/components/RunView.svelte';
  import { getLive } from '#lib/live.svelte';
  import { runName } from '#lib/names';
  import { livePage } from '#lib/paths';

  const { params }: { params: { job: string; run: string; part?: string } } = $props();
  const live = getLive();
  const name = $derived(runName(params.job, params.run));
  const pageOf = (part: string): string => livePage(params.job, params.run, part);
  const topic = live.take(() => `run:${params.job}/${params.run}`);
  const run = $derived(topic.latest as Run | null | undefined);
</script>

<svelte:head><title>{`${name} · Souschef`}</title></svelte:head>

<h1 class="unseen">{name}</h1>
<div class={['panels', { still: live.still }]}>
  {#if run}
    {#key `${run.job} ${run.run}`}
      <RunView {run} part={params.part} now={live.time} {pageOf} />
    {/key}
  {:else if run === null}
    <p>Souschef does not know this run.</p>
  {:else}
    <Loading />
  {/if}
</div>
