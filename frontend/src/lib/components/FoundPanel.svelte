<!-- @component What each past build of a product found in the build caches, the newest first. The product is chosen
here. -->
<script lang="ts">
  import type { BuildRow, ProjectEntry } from '#lib/boundary';
  import { productShown, productsOf } from '#lib/names';
  import FoundRow from './FoundRow.svelte';
  import Key from './Key.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    entry: ProjectEntry;
    machine: string;
    /** The builds read so far, of every product. */
    rows: BuildRow[];
    /** Asks for older ones; undefined when these are all. */
    onmore: (() => void) | undefined;
  }
  const { entry, machine, rows, onmore }: Props = $props();

  const products = $derived(productsOf(entry, machine));
  let picked = $state('');
  const product = $derived(productShown(products, picked));

  /** The builds of the product. A run in which nothing was built is none. */
  const builds = $derived(
    rows.flatMap((row) =>
      row.part !== null && row.products.some(({ name }) => name === product) ? [{ row, part: row.part }] : [],
    ),
  );
  const most = $derived(Math.max(1, ...builds.map(({ row }) => row.lookups?.wanted ?? 0)));
  /** Whether one of them looked for something, so that there is a bar to explain. */
  const looked = $derived(builds.some(({ row }) => row.lookups?.wanted));
  const MEANINGS = [
    { word: 'found', colour: 'amount' },
    { word: 'not found', colour: 'unmade' },
  ];
</script>

{#snippet choices()}
  {#if product !== undefined && products.length > 1}
    <Switch
      label="Product"
      options={products.map(({ name }) => name)}
      chosen={product}
      onchoose={(chosen: string) => (picked = chosen)}
    />
  {/if}
{/snippet}

<Panel title="What each build found" columns={7} controls={choices}>
  {#if builds.length > 0}
    <div>
      <div class="row cells heads of-found">
        <span>Run</span><span>Outputs looked for</span><span>Found</span><span class="wide">Started</span>
      </div>
      <ul class="list" aria-label="Builds">
        {#each builds as { row, part } (`${row.job} ${row.run} ${part}`)}
          <FoundRow {row} {part} {most} />
        {/each}
      </ul>
      {#if looked}<Key meanings={MEANINGS} />{/if}
    </div>
  {:else if !onmore}
    <p class="missing">No build yet.</p>
  {/if}
  {#if onmore}<button class="button more" onclick={onmore}>More</button>{/if}
</Panel>
