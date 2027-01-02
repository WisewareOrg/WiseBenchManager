<!-- @component A past run. -->
<script lang="ts">
  import { page } from '$app/state';
  import { getRun, type Run } from '#lib/boundary';
  import Loading from '#lib/components/Loading.svelte';
  import PageHead from '#lib/components/PageHead.svelte';
  import RunView from '#lib/components/RunView.svelte';
  import { getLive } from '#lib/live.svelte';
  import { chosenPart, isBuild } from '#lib/names';
  import { runPage } from '#lib/paths';

  const { params }: { params: { job: string; run: string; part?: string; tab?: string } } = $props();
  const live = getLive();
  const pageOf = (...part: string[]): string => runPage(params.job, params.run, ...part);

  const job = $derived(params.job);
  const number = $derived(params.run);
  const named = (): string[] => [job, number];
  /** What was read of the run that the address names, so nothing once it names another. */
  let read = $derived.by<{ run?: Run; trouble: string }>(() => {
    void named();
    return { trouble: '' };
  });
  const run = $derived(read.run);
  /** Why there is no run to show; empty while it is on its way. */
  const trouble = $derived(read.trouble);

  /** The test that the address names; empty for none. */
  const test = $derived(page.url.searchParams.get('test') ?? '');
  const chosen = $derived(run && chosenPart(run, params.part)?.part);
  /** The kind of machine that the chosen part is for; null while that is not known. */
  const kind = $derived(run && chosen ? { project: run.project, machine: chosen.machine ?? '-' } : null);

  // What Jenkins deletes changes a past run, and so does what is read of it later.
  $effect(() => {
    void live.history();
    let current = true;
    void getRun(job, number)
      .catch(() => ({ status: 503 as const }))
      .then((answer) => {
        if (!current) return;
        if (answer.status === 200) read = { ...read, run: answer.data };
        else {
          const why = answer.status === 404 ? 'Souschef does not know this run.' : 'This run cannot be read.';
          read = { ...read, trouble: why };
        }
      });
    return () => {
      current = false;
    };
  });
</script>

<PageHead section={chosen && !isBuild(chosen) ? 'Tests' : 'Builds'} {kind} run={params} />
<div class="panels">
  {#if run}
    <RunView {run} part={params.part} {test} tab={params.tab} now={live.time} {pageOf} />
  {:else if trouble}
    <p>{trouble}</p>
  {:else}
    <Loading />
  {/if}
</div>
