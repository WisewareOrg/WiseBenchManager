<!-- @component The past builds for one kind of machine, the newest first: all of them, or those that failed. -->
<script lang="ts">
  import type { BuildRow as Row } from '#lib/boundary';
  import { pressed } from '#lib/rows';
  import BuildRow from './BuildRow.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    rows: Row[];
    /** Asks for more of them; undefined when these are all. */
    onmore: (() => void) | undefined;
  }
  const { rows, onmore }: Props = $props();

  const FAILED = 'Failed only';
  let which = $state('All');
  /** The row that is open; empty for none. */
  let open = $state('');

  const keyOf = ({ job, run, part }: Row): string => `${job} ${run} ${part ?? ''}`;
  const shown = $derived(which === FAILED ? rows.filter(({ state }) => state === 'failed') : rows);
  /** What is said when there is nothing to list. */
  const none = $derived.by(() => {
    if (rows.length === 0) return 'No build yet.';
    if (!onmore) return 'No build failed.';
    return rows.length === 1 ? 'The newest did not fail.' : `None of the newest ${String(rows.length)} failed.`;
  });
</script>

{#snippet choice()}<Switch
    label="Shown"
    options={['All', FAILED]}
    chosen={which}
    onchoose={(chosen: string) => (which = chosen)}
  />{/snippet}

<Panel title="Builds, run by run" controls={rows.length > 0 ? choice : undefined}>
  {#if shown.length > 0}
    <div>
      <div class="row cells heads of-builds">
        <span></span><span>Run</span><span class="what wide">What was built</span><span>Took</span>
        <span class="wide">Made again</span><span class="wide">Started</span>
      </div>
      <ul class="opening" aria-label="Builds">
        {#each shown as row (keyOf(row))}
          <BuildRow {row} open={keyOf(row) === open} onpress={() => (open = pressed(open, keyOf(row)))} />
        {/each}
      </ul>
    </div>
  {:else}
    <p class="missing">{none}</p>
  {/if}
  {#if onmore}<button class="button more" onclick={onmore}>More</button>{/if}
</Panel>
