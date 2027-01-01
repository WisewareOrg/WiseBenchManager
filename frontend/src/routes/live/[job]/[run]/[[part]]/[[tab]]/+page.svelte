<!-- @component An unfinished run, kept current to its end and beyond. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import Loading from '#lib/components/Loading.svelte';
  import PageHead from '#lib/components/PageHead.svelte';
  import RunView from '#lib/components/RunView.svelte';
  import { getLive } from '#lib/live.svelte';
  import { livePage } from '#lib/paths';

  const { params }: { params: { job: string; run: string; part?: string; tab?: string } } = $props();
  const live = getLive();
  const pageOf = (...part: string[]): string => livePage(params.job, params.run, ...part);
  const topic = live.take(() => `run:${params.job}/${params.run}`);
  const run = $derived(topic.latest as Run | null | undefined);
</script>

<PageHead section="Live" run={params} />
<div class={['panels', { still: live.still }]}>
  {#if run}
    {#key `${run.job} ${run.run}`}
      <RunView {run} part={params.part} tab={params.tab} now={live.time} {pageOf} />
    {/key}
  {:else if run === null}
    <p>Souschef does not know this run.</p>
  {:else}
    <Loading />
  {/if}
</div>
