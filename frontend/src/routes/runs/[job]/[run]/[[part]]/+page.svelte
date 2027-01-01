<!-- @component A past run. -->
<script lang="ts">
  import { getRun, type Run } from '#lib/boundary';
  import Loading from '#lib/components/Loading.svelte';
  import RunView from '#lib/components/RunView.svelte';
  import { getLive } from '#lib/live.svelte';
  import { runName } from '#lib/names';
  import { runPage } from '#lib/paths';

  const { params }: { params: { job: string; run: string; part?: string } } = $props();
  const live = getLive();
  const name = $derived(runName(params.job, params.run));
  const pageOf = (part: string): string => runPage(params.job, params.run, part);

  let run = $state.raw<Run>();
  /** Why there is no run to show; empty while it is on its way. */
  let trouble = $state('');

  // What Jenkins deletes changes a past run, and so does what is read of it later.
  $effect(() => {
    void live.history();
    let current = true;
    void getRun(params.job, params.run)
      .catch(() => ({ status: 503 as const }))
      .then((answer) => {
        if (!current) return;
        if (answer.status === 200) run = answer.data;
        else trouble = answer.status === 404 ? 'Souschef does not know this run.' : 'This run cannot be read.';
      });
    return () => {
      current = false;
    };
  });
</script>

<svelte:head><title>{`${name} · Souschef`}</title></svelte:head>

<h1 class="unseen">{name}</h1>
<div class="panels">
  {#if run}
    <RunView {run} part={params.part} now={live.time} {pageOf} />
  {:else if trouble}
    <p>{trouble}</p>
  {:else}
    <Loading />
  {/if}
</div>
