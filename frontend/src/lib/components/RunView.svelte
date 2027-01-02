<!-- @component The page of a run, whether it goes on or is over: the run as a whole, the part that is chosen, its files
and its log. -->
<script lang="ts">
  import { untrack } from 'svelte';
  import type { Run } from '#lib/boundary';
  import { chosenPart, firstChoice } from '#lib/names';
  import FilesPanel from './FilesPanel.svelte';
  import HeadPanel from './HeadPanel.svelte';
  import LogPanel from './LogPanel.svelte';
  import PartView from './PartView.svelte';

  interface Props {
    run: Run;
    /** The part that the address names. */
    part: string | undefined;
    /** What the address names of that part. */
    tab: string | undefined;
    /** The test of it that the address names; empty for none. */
    test?: string;
    now: number;
    /** The address of this page with a part chosen, and what is shown of it. */
    pageOf: (...part: string[]) => string;
  }
  const { run, part, tab, test = '', now, pageOf }: Props = $props();

  /** What is chosen where the address names no part. It stays so while the run goes on. */
  const first = untrack(() => firstChoice(run));
  const chosen = $derived(chosenPart(run, part, first));
</script>

<HeadPanel {run} {chosen} {now} {pageOf} />
{#if chosen}
  {#key chosen.part.part}
    <PartView {run} of={chosen} {tab} {test} {now} {pageOf} />
  {/key}
{/if}
<FilesPanel {run} />
<LogPanel {run} />
