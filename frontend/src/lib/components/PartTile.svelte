<!-- @component A build or a test run of an unfinished run: how it stands, how far it is, and what
it is busy with or waits for. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { Run } from '#lib/boundary';
  import { duration, share, silence, since } from '#lib/format';
  import { holderName, isBuild, type Named, resultName } from '#lib/names';
  import { done, fails, progress } from '#lib/results';
  import { livePage } from '#lib/paths';
  import Mark from './Mark.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    of: Named;
    now: number;
  }
  const { run, of, now }: Props = $props();
  const part = $derived(of.part);

  /** How much is done and how much there is, while it runs and both are known. */
  const steps = $derived.by(() => {
    if (part.state !== 'running') return null;
    if (isBuild(part)) return part.steps;
    return part.results && part.total ? { done: done(part.results), total: part.total } : null;
  });
  const figure = $derived.by(() => {
    if (part.state === 'notrun') return 'not run';
    if (part.state !== 'running') return duration(part.durationMs);
    if (!isBuild(part)) return progress(part);
    return steps ? share(steps.done, steps.total) : 'not recorded';
  });

  /** What a running part is at: the step that has run longest, or the test that is on. */
  const busy = $derived.by(() => {
    if (part.state !== 'running') return [];
    const all = isBuild(part)
      ? part.working.map(({ software, step, since: from }) => ({
          what: `${software} ${step.replaceAll('_', ' ')}`,
          from,
        }))
      : (part.results ?? [])
          .filter(({ outcome }) => outcome === 'running')
          .map(({ name, startedAt }) => ({ what: Object.values(resultName(name)).join(' '), from: startedAt }));
    return all
      .map(({ what, from }) => ({ what, ms: since(from, now), rank: from ?? Number.MAX_VALUE }))
      .sort((a, b) => a.rank - b.rank)
      .slice(0, 1);
  });
  const failed = $derived(part.state === 'running' && !isBuild(part) ? (part.results ?? []).filter(fails).length : 0);
</script>

<StandsOut as="li" class={['card', 'tile', part.state]} look={part.state === 'failed' ? 'red' : null}>
  <Mark state={part.state} />
  {#if part.holder}
    <span class="name">{of.name}</span>
    <span class="second">{holderName(part.holder, run, part, 'after')}</span>
  {:else}
    <a class="name" href={resolve(livePage(run.job, run.run, part.part))}>{of.name}</a>
  {/if}
  {#if failed > 0}
    <StandsOut look="red" class="chip">{`${String(failed)} failed`}</StandsOut>
  {/if}
  {#if part.silent}
    <StandsOut look="yellow" class="chip">{`silent for ${silence(since(part.lastOutputAt, now))}`}</StandsOut>
  {:else if !part.holder}
    <span class="amount">{figure}</span>
  {/if}
  {#if steps}
    <progress class="bar" aria-hidden="true" value={steps.done} max={steps.total}></progress>
  {/if}
  {#each busy as { what, ms } (what)}
    <span class="second busy"><span title={what}>{what}</span><span>{duration(ms)}</span></span>
  {/each}
  {#if of.during}
    <span class="second">{`during ${of.during}`}</span>
  {/if}
</StandsOut>
