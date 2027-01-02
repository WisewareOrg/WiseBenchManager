<!-- @component The past images of a project for one kind of machine, one image at a time: how its size went, what takes
the space in it, and what changed from one build to the next. -->
<script lang="ts">
  import { askPages } from '#lib/ask';
  import { getImage, getImages, type ImageHistory } from '#lib/boundary';
  import { getFrame } from '#lib/frame.svelte';
  import { getLive } from '#lib/live.svelte';
  import { productsOf } from '#lib/names';
  import type { ListView } from '#lib/sizes';
  import ImagesPanel from './ImagesPanel.svelte';
  import Loading from './Loading.svelte';
  import MapPanel from './MapPanel.svelte';
  import Panel from './Panel.svelte';
  import SizesPanel from './SizesPanel.svelte';
  import SoftwarePanel from './SoftwarePanel.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();
  const frame = getFrame();

  /** The names of the images; undefined until the project is known, and null when it cannot be. */
  const names = $derived.by(() => {
    const entry = frame.projectOf(project);
    return entry && productsOf(entry, machine).flatMap(({ name, image }) => (image ? [name] : []));
  });
  let picked = $state('');
  const name = $derived(names?.includes(picked) ? picked : (names?.[0] ?? ''));

  const NONE: ImageHistory = { images: [], software: [] };
  /** An image from build to build, which is empty when none has made it; null when that cannot be read. */
  async function historyOf(image: string): Promise<ImageHistory | null> {
    const answer = await getImage(project, machine, image).catch(() => ({ status: 503 as const }));
    if (answer.status === 200) return answer.data;
    return answer.status === 404 ? NONE : null;
  }

  let pages = $state(1);
  const list = live.ask(() => askPages((before) => getImages(project, machine, before), pages));
  const one = live.ask(
    () => (name === '' ? undefined : historyOf(name)),
    () => name,
  );
  const rows = $derived(list.latest);
  const history = $derived(name === '' ? NONE : one.latest);
  /** The software in the images; undefined where there is none to show. */
  const held = $derived(history?.images.length ? history : undefined);

  /** What a person has made of the list of software. */
  let view = $state.raw<ListView>({ folded: true, deep: false, sought: '', open: '' });
</script>

<div class="panels">
  {#if names === null}
    <p>These images cannot be read.</p>
  {:else if names === undefined}
    <Loading />
  {:else}
    <SizesPanel {history} {names} {name} onchoose={(chosen: string) => (picked = chosen)} />
    {#if held}
      <MapPanel
        history={held}
        chosen={view.open}
        onchoose={(open: string) => (view = { ...view, folded: false, sought: '', open })}
      />
    {:else if history === undefined}
      <Loading columns={5} />
    {/if}
    {#if history?.images.length !== 0}
      {#if rows}
        <ImagesPanel
          rows={rows.rows.filter((row) => row.name === name)}
          onmore={rows.next === null ? undefined : () => pages++}
        />
      {:else if rows === null}
        <Panel title="Images, run by run" columns={7}><p class="missing">These images cannot be read.</p></Panel>
      {:else}
        <Loading columns={7} />
      {/if}
    {/if}
    {#if held}<SoftwarePanel history={held} {view} onview={(now: ListView) => (view = now)} />{/if}
  {/if}
</div>
