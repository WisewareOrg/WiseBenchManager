<!-- @component The past images of a project for one kind of machine, one image at a time: how its size went, what takes
the space in it, and what changed from one build to the next. -->
<script lang="ts">
  import { askPages, type Rows } from '#lib/ask';
  import { getImage, getImages, type ImageHistory, type ImageRow } from '#lib/boundary';
  import { getFrame } from '#lib/frame.svelte';
  import { getLive } from '#lib/live.svelte';
  import { productsOf } from '#lib/names';
  import type { ListView } from '#lib/sizes';
  import ImagesList from './ImagesList.svelte';
  import Loading from './Loading.svelte';
  import MapPanel from './MapPanel.svelte';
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
  async function historyOf(image: string): Promise<{ name: string; history: ImageHistory | null }> {
    const answer = await getImage(project, machine, image).catch(() => ({ status: 503 as const }));
    if (answer.status === 200) return { name: image, history: answer.data };
    return { name: image, history: answer.status === 404 ? NONE : null };
  }

  let pages = $state(1);
  const list = live.ask((last: Rows<ImageRow> | null | undefined) =>
    askPages((before) => getImages(project, machine, before), pages, last),
  );
  const one = live.ask(async () => (name === '' ? undefined : await historyOf(name)));
  const rows = $derived(list.latest);
  const shown = $derived(one.latest);
  const history = $derived(names && (name === '' ? NONE : shown?.history));

  /** What a person has made of the list of software. */
  let view = $state.raw<ListView>({ folded: true, deep: false, sought: '', open: '' });
</script>

<div class="panels">
  {#if rows === null || history === null}
    <p>These images cannot be read.</p>
  {:else if !rows || !history || !names}
    <Loading />
  {:else}
    <SizesPanel {history} {names} {name} onchoose={(chosen: string) => (picked = chosen)} />
    {#if history.images.length > 0}
      <MapPanel
        {history}
        chosen={view.open}
        onchoose={(open: string) => (view = { ...view, folded: false, sought: '', open })}
      />
      <ImagesList
        rows={rows.rows.filter((row) => row.name === shown?.name)}
        onmore={rows.next === null ? undefined : () => pages++}
      />
      <SoftwarePanel {history} {view} onview={(now: ListView) => (view = now)} />
    {/if}
  {/if}
</div>
