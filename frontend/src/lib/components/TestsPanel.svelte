<!-- @component The past test runs on one kind of machine, the newest first: of every set of tests or of one, and all of
them or those that failed. -->
<script lang="ts">
  import type { TestRow as Row } from '#lib/boundary';
  import { meaningsOf } from '#lib/results';
  import { pressed } from '#lib/rows';
  import Key from './Key.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';
  import TestRow from './TestRow.svelte';

  interface Props {
    rows: Row[];
    /** Asks for more of them; undefined when these are all. */
    onmore: (() => void) | undefined;
  }
  const { rows, onmore }: Props = $props();

  /** The choice of every set; no set has an empty name. */
  const EVERY = '';
  const FAILED = 'Failed only';
  let set = $state(EVERY);
  let which = $state('All');
  /** The row that is open; empty for none. */
  let open = $state('');

  const keyOf = ({ job, run, part }: Row): string => `${job} ${run} ${part}`;
  const sets = $derived([...new Set(rows.map(({ label }) => label))].sort((a, b) => a.localeCompare(b)));
  const own = $derived(set === EVERY ? rows : rows.filter(({ label }) => label === set));
  const shown = $derived(which === FAILED ? own.filter(({ state }) => state === 'failed') : own);
  const meanings = $derived(meaningsOf(shown.flatMap(({ strip }) => strip ?? [])));
  /** What is said when there is nothing to list. */
  const none = $derived.by(() => {
    if (rows.length === 0) return 'No test yet.';
    if (!onmore) return 'No test failed.';
    return own.length === 1 ? 'The newest did not fail.' : `None of the newest ${String(own.length)} failed.`;
  });
</script>

{#snippet choices()}
  {#if sets.length > 1}
    <Switch
      label="Set"
      options={[EVERY, ...sets]}
      chosen={set}
      words={(option: string) => option || 'All tests'}
      onchoose={(chosen: string) => (set = chosen)}
    />
  {/if}
  <Switch label="Shown" options={['All', FAILED]} chosen={which} onchoose={(chosen: string) => (which = chosen)} />
{/snippet}

<Panel title="Tests, run by run" controls={rows.length > 0 ? choices : undefined}>
  {#if shown.length > 0}
    <div>
      {#if meanings.length > 0}
        <div class="explained">
          <Key {meanings} />
          <span class="caption">higher: took longer; failed: always full height</span>
        </div>
      {/if}
      <div class="row cells heads of-testruns">
        <span></span><span>Run</span><span class="set">Tests</span><span class="wide">Time of each test</span>
        <span>Result</span><span class="roomy">Took</span><span class="wide">Started</span>
      </div>
      <ul class="opening" aria-label="Tests">
        {#each shown as row (keyOf(row))}
          <TestRow {row} open={keyOf(row) === open} onpress={() => (open = pressed(open, keyOf(row)))} />
        {/each}
      </ul>
    </div>
  {:else}
    <p class="missing">{none}</p>
  {/if}
  {#if onmore}<button class="button more" onclick={onmore}>More</button>{/if}
</Panel>
