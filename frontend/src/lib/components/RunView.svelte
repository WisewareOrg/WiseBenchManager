<!-- @component The page of a run, whether it goes on or is over: the run as a whole, the part that is chosen, its files
and its log. -->
<script lang="ts">
  import { untrack } from 'svelte';
  import type { Run } from '#lib/boundary';
  import { firstChoice, named } from '#lib/names';
  import FilesPanel from './FilesPanel.svelte';
  import HeadPanel from './HeadPanel.svelte';
  import LogPanel from './LogPanel.svelte';
  import PartView from './PartView.svelte';

  interface Props {
    run: Run;
    /** The part that the address names. */
    part: string | undefined;
    now: number;
    /** The address of this page with a part chosen. */
    pageOf: (part: string) => string;
  }
  const { run, part, now, pageOf }: Props = $props();

  /** What is chosen where the address names no part. It stays so while the run goes on. */
  const first = untrack(() => firstChoice(run));
  const all = $derived(named(run));
  const chosen = $derived(
    [part, first, firstChoice(run)].flatMap((key) => all.filter((other) => other.part.part === key)).at(0),
  );
</script>

<HeadPanel {run} {chosen} {now} {pageOf} />
{#if chosen}
  {#key chosen.part.part}
    <PartView {run} of={chosen} {now} />
  {/key}
{/if}
<FilesPanel {run} />
<LogPanel {run} />
