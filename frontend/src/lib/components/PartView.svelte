<!-- @component The part of a run that is chosen: what it does while it goes on, what came of it once it is over. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import { holderEnding, isBuild, type Named } from '#lib/names';
  import BuildView from './BuildView.svelte';
  import LimitsPanel from './LimitsPanel.svelte';
  import OutcomePanel from './OutcomePanel.svelte';
  import Panel from './Panel.svelte';
  import PartPanel from './PartPanel.svelte';
  import ResultsPanel from './ResultsPanel.svelte';

  interface Props {
    run: Run;
    of: Named;
    /** What the address names of the part. */
    tab: string | undefined;
    now: number;
    /** The address of this page with a part chosen, and what is shown of it. */
    pageOf: (...part: string[]) => string;
  }
  const { run, of, tab, now, pageOf }: Props = $props();
  const part = $derived(of.part);

  /** What is said of a part that has nothing else to show; empty for any other. */
  const note = $derived.by(() => {
    if (part.holder) return `Waiting${holderEnding(part.holder, run, part, 'after')}`;
    return part.state === 'notrun' ? 'It did not run.' : '';
  });
</script>

{#if note}
  <Panel title={`${of.name} ${of.machine}`}><p class="missing">{note}</p></Panel>
{:else if isBuild(part)}
  <BuildView {run} {of} build={part} {tab} {now} {pageOf} />
{:else if part.state !== 'running'}
  <OutcomePanel {of} tests={part} />
  <LimitsPanel tests={part} />
{:else if part.results}
  <ResultsPanel {of} tests={part} results={part.results} {now} />
{:else}
  <PartPanel {of} {now}><p class="missing">Not recorded</p></PartPanel>
{/if}
