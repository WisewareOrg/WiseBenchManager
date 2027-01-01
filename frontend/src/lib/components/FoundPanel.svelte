<!-- @component What each past build of a product found in the build caches, the newest first. The product and the kind of
machine are chosen here. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { BuildRow, Product, ProjectEntry } from '#lib/boundary';
  import { machineName, productsOf } from '#lib/names';
  import { cachesPage } from '#lib/paths';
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
  /** The product that is shown: an image at first, where there is one. */
  const product = $derived(
    [({ name }: Product) => name === picked, ({ image }: Product) => image, () => true]
      .flatMap((fits) => products.filter((one) => fits(one)))
      .at(0)?.name,
  );

  /** The builds of the product. A run in which nothing was built is none. */
  const builds = $derived(
    rows.flatMap((row) =>
      row.part !== null && row.products.some(({ name }) => name === product) ? [{ row, part: row.part }] : [],
    ),
  );
  const most = $derived(Math.max(1, ...builds.map(({ row }) => row.lookups?.wanted ?? 0)));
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
  {#if entry.machines.length > 1}
    <div class="switch" role="group" aria-label="Kind of machine">
      {#each entry.machines as of (of.machine)}
        <a
          href={resolve(cachesPage(entry.project, of.machine))}
          aria-current={of.machine === machine ? 'true' : undefined}
        >
          {machineName(of.machine)}
        </a>
      {/each}
    </div>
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
      {#if most > 1}<Key meanings={MEANINGS} />{/if}
    </div>
  {:else if !onmore}
    <p class="missing">No build yet.</p>
  {/if}
  {#if onmore}<button class="button more" onclick={onmore}>More</button>{/if}
</Panel>
