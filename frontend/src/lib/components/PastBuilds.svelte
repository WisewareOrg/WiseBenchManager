<!-- @component The past builds of a project for one kind of machine: how long those of a product took, and all of them
one by one. -->
<script lang="ts">
  import { ask, askPages } from '#lib/ask';
  import { getBuilds, getProduct } from '#lib/boundary';
  import { getFrame } from '#lib/frame.svelte';
  import { getLive } from '#lib/live.svelte';
  import { productShown, productsOf } from '#lib/names';
  import BuildsPanel from './BuildsPanel.svelte';
  import Loading from './Loading.svelte';
  import Panel from './Panel.svelte';
  import TimePanel from './TimePanel.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();
  const frame = getFrame();

  /** What is built for this kind of machine; undefined until the project is known, and null when it cannot be. */
  const products = $derived.by(() => {
    const entry = frame.projectOf(project);
    return entry && productsOf(entry, machine);
  });
  let picked = $state('');
  const product = $derived(productShown(products ?? [], picked));

  let pages = $state(1);
  const list = live.ask(() => askPages((before) => getBuilds(project, machine, before), pages));
  const one = live.ask(
    () => (product === undefined ? undefined : ask(getProduct(project, machine, product))),
    () => product ?? '',
  );
  const builds = $derived(list.latest);
  const history = $derived(products && (product === undefined ? { builds: [] } : one.latest));
</script>

<div class="panels">
  {#if products !== undefined}
    <TimePanel
      {history}
      names={(products ?? []).map(({ name }) => name)}
      {product}
      onchoose={(chosen: string) => (picked = chosen)}
    />
  {:else}
    <Loading />
  {/if}
  {#if builds}
    <BuildsPanel rows={builds.rows} onmore={builds.next === null ? undefined : () => pages++} />
  {:else if builds === null}
    <Panel title="Builds, run by run"><p class="missing">These builds cannot be read.</p></Panel>
  {:else}
    <Loading />
  {/if}
</div>
