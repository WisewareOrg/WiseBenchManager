<!-- @component What a build did that is over, and why it failed if it did. -->
<script lang="ts">
  import { ask } from '#lib/ask';
  import { type Build, getBuild, type Run } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';
  import FailedSteps from './FailedSteps.svelte';
  import Loading from './Loading.svelte';
  import TimelinePanel from './TimelinePanel.svelte';

  const { run, build }: { run: Run; build: Build } = $props();
  const live = getLive();
  const answer = live.ask(() => ask(getBuild(run.job, run.run, build.part)));
  const detail = $derived(answer.latest);
</script>

{#if build.state === 'failed'}
  <div class="wide-row">
    {#if build.failures.length > 0}
      <FailedSteps failures={build.failures} />
    {:else}
      <p class="missing">No failed step was recorded. The log of this run may tell why.</p>
    {/if}
  </div>
{/if}
{#if detail}
  <TimelinePanel {build} {detail} />
{:else if detail === null}
  <p class="wide-row">This build cannot be read.</p>
{:else}
  <Loading />
{/if}
