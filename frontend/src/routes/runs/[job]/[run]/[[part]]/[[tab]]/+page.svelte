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
  /** The run that the address names, or why there is none to show; null when it cannot be read. */
  async function named(): Promise<{ run?: Run; trouble: string } | null> {
    const answer = await getRun(job, number).catch(() => ({ status: 503 as const }));
    if (answer.status === 200) return { run: answer.data, trouble: '' };
    return answer.status === 404 ? { trouble: 'Souschef does not know this run.' } : null;
  }
  // What is read of a past run later changes it.
  const answer = live.ask(named, () => `${job} ${number}`);
  const run = $derived(answer.latest?.run);

  /** The test that the address names; empty for none. */
  const test = $derived(page.url.searchParams.get('test') ?? '');
  const chosen = $derived(run && chosenPart(run, params.part)?.part);
  /** The kind of machine that the chosen part is for; null while that is not known. */
  const kind = $derived(run && chosen ? { project: run.project, machine: chosen.machine ?? '-' } : null);
</script>

<PageHead section={chosen && !isBuild(chosen) ? 'Tests' : 'Builds'} {kind} run={params} />
<div class="panels">
  {#if run}
    <RunView {run} part={params.part} {test} tab={params.tab} now={live.time} {pageOf} />
  {:else if answer.latest === undefined}
    <Loading />
  {:else}
    <p>{answer.latest?.trouble ?? 'This run cannot be read.'}</p>
  {/if}
</div>
