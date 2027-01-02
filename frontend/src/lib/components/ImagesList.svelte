<!-- @component The past images of one name, the newest first: those that differ from the one before, or all. -->
<script lang="ts">
  import type { ImageRow as Row } from '#lib/boundary';
  import { pressed } from '#lib/builds';
  import ImageRow from './ImageRow.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    rows: Row[];
    /** Asks for more of them; undefined when these are all. */
    onmore: (() => void) | undefined;
  }
  const { rows, onmore }: Props = $props();

  const CHANGED = 'Changed only';
  let which = $state(CHANGED);
  /** The row that is open; empty for none. */
  let open = $state('');

  const keyOf = ({ job, run, part }: Row): string => `${job} ${run} ${part}`;
  const differs = ({ grew, changes }: Row): boolean => Boolean(grew) || Boolean(changes?.length);
  /** Whether nobody knows if it differs; the first image has nothing to differ from. */
  const unsure = (row: Row): boolean =>
    !differs(row) && row.since !== null && (row.grew === null || row.changes === null);

  const shown = $derived(which === CHANGED ? rows.filter((row) => differs(row)) : rows);
  const leftOut = $derived(which === CHANGED ? rows.filter((row) => unsure(row)).length : 0);
  /** What is said when there is nothing to list. */
  const none = $derived.by(() => {
    if (which !== CHANGED || shown.length > 0 || leftOut > 0) return '';
    return onmore
      ? `None of the newest ${String(rows.length)} differs from the one before it.`
      : 'No image differs from the one before it.';
  });
</script>

{#snippet choice()}<Switch
    label="Shown"
    options={[CHANGED, 'All']}
    chosen={which}
    onchoose={(chosen: string) => (which = chosen)}
  />{/snippet}

<Panel title="Images, run by run" columns={7} controls={choice}>
  <div>
    {#if shown.length > 0}
      <div class="row cells heads of-images">
        <span>Run</span><span>Size</span><span>Changed</span><span class="pieces">Software</span>
      </div>
      <ul class="opening" aria-label="Images">
        {#each shown as row (keyOf(row))}
          <ImageRow {row} open={keyOf(row) === open} onpress={() => (open = pressed(open, keyOf(row)))} />
        {/each}
      </ul>
    {/if}
    {#if none}<p class="row missing">{none}</p>{/if}
    {#if leftOut > 0}<p class="row minor">{`${String(leftOut)} left out: changes not recorded`}</p>{/if}
  </div>
  {#if onmore}<button class="button more" onclick={onmore}>More</button>{/if}
</Panel>
