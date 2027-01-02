<!-- @component A build that has started, a tab at a time: what it is at while it runs, and what it did once it is over,
with why it failed if it did. -->
<script lang="ts">
  import { ask } from '#lib/ask';
  import { type Build, getBuild, type Run } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';
  import type { Named } from '#lib/names';
  import FailedSteps from './FailedSteps.svelte';
  import ImagePanels from './ImagePanels.svelte';
  import Loading from './Loading.svelte';
  import LookupsPanel from './LookupsPanel.svelte';
  import OutputsPanel from './OutputsPanel.svelte';
  import Panel from './Panel.svelte';
  import StepsPanel from './StepsPanel.svelte';
  import Tabs from './Tabs.svelte';
  import TimelinePanel from './TimelinePanel.svelte';
  import WarningsPanel from './WarningsPanel.svelte';
  import WhyPanels from './WhyPanels.svelte';

  interface Props {
    run: Run;
    of: Named;
    build: Build;
    /** The tab that the address names. */
    tab: string | undefined;
    now: number;
    /** The address of this page with a part chosen, and what is shown of it. */
    pageOf: (...part: string[]) => string;
  }
  const { run, of, build, tab, now, pageOf }: Props = $props();
  const live = getLive();

  const over = $derived(build.state !== 'running');
  // Each a value of its own, since every message of the stream replaces the run.
  const job = $derived(run.job);
  const number = $derived(run.run);
  const part = $derived(build.part);
  const answer = live.ask(async () => (over ? await ask(getBuild(job, number, part)) : undefined));
  const detail = $derived(answer.latest);

  const tabs = $derived([
    { name: over ? 'Timeline' : 'Steps', key: '' },
    ...(over
      ? [
          { name: 'Why it was built', key: 'why' },
          { name: 'Build caches', key: 'caches' },
          { name: 'Software', key: 'software' },
        ]
      : []),
    { name: 'Warnings', key: 'warnings', count: build.warnings?.length },
  ]);
  const open = $derived(tabs.some(({ key }) => key === tab) ? tab : '');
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
<Tabs
  label="Build"
  tabs={tabs.map(({ name, key, count }) => ({
    name,
    count,
    page: pageOf(build.part, ...(key ? [key] : [])),
    open: key === open,
  }))}
/>
{#if open === 'warnings'}
  <WarningsPanel warnings={build.warnings} />
{:else if !over}
  <StepsPanel {of} {build} {now} />
{:else if detail === undefined}
  <Loading />
{:else if detail === null}
  <p class="wide-row">This build cannot be read.</p>
{:else if open === 'why'}
  <WhyPanels {run} {build} {detail} />
{:else if open === 'caches'}
  <LookupsPanel lookups={build.lookups} />
  <OutputsPanel outputs={detail.outputs} />
{:else if open === 'software'}
  {#each detail.images as image (image.name)}
    <ImagePanels {run} {image} />
  {:else}
    <Panel title="Software"><p class="missing">This build made no image.</p></Panel>
  {/each}
{:else}
  <TimelinePanel {build} {detail} why={pageOf(build.part, 'why')} />
{/if}
