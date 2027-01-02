<!-- @component Why a build made software again: the layers that changed, what set the work off, and how that came to
the piece of software that is chosen. The address can name that piece behind a `#`. -->
<script lang="ts">
  import { page } from '$app/state';
  import { ask } from '#lib/ask';
  import { type Build, type BuildDetail, getDependencies, type Run } from '#lib/boundary';
  import { needsOf, originsOf } from '#lib/dependencies';
  import { getLive } from '#lib/live.svelte';
  import { pressed } from '#lib/rows';
  import DependencyPanel from './DependencyPanel.svelte';
  import LayersPanel from './LayersPanel.svelte';
  import Loading from './Loading.svelte';
  import OriginsPanel from './OriginsPanel.svelte';
  import Panel from './Panel.svelte';
  import PiecesPanel from './PiecesPanel.svelte';

  const { run, build, detail }: { run: Run; build: Build; detail: BuildDetail } = $props();
  const live = getLive();

  // Each a value of its own, since every message of the stream replaces the run.
  const job = $derived(run.job);
  const number = $derived(run.run);
  const part = $derived(build.part);
  const answer = live.ask(() => ask(getDependencies(job, number, part)));
  const graph = $derived(answer.latest);

  /** The piece that was chosen, and the key of the origin that is pressed; empty for none. */
  let chosen = $state('');
  let picked = $state('');

  /** An unfinished run does not know its causes yet, which is not the same as causes that nobody knows. */
  const unknown = $derived(run.state === 'running' ? 'Known once the run has finished' : '');
  const origins = $derived(unknown ? [] : originsOf(detail.rebuilt ?? []));
  const none = $derived.by(() => {
    if (!detail.rebuilt) return 'Not recorded';
    return detail.rebuilt.length === 0
      ? 'Nothing was made again: every piece of software came from the build caches.'
      : unknown;
  });

  const origin = $derived(origins.find(({ key }) => key === picked));
  /** What was made again, as far as the origin that is pressed set it off. */
  const made = $derived(origin?.made ?? detail.rebuilt);
  const again = $derived(detail.rebuilt && new Map(detail.rebuilt.map((piece) => [piece.software, piece])));
  const reused = $derived((graph?.software ?? []).filter((software) => !again?.has(software)));

  const software = $derived.by(() => {
    const known = [...(made ?? []).map((piece) => piece.software), ...(origin ? [] : reused)];
    return (
      known.find((name) => name === chosen) ??
      known.find((name) => `#${encodeURIComponent(name)}` === page.url.hash) ??
      known.at(0)
    );
  });

  function choose(name: string): void {
    chosen = name;
    if (!origin?.made.some((piece) => piece.software === name)) picked = '';
  }
  function pick(key: string): void {
    picked = pressed(picked, key);
  }
</script>

<LayersPanel {run} layers={detail.layers} />
<div class="whys">
  <OriginsPanel {origins} {none} {picked} onpick={pick} />
  <PiecesPanel {made} reused={origin ? [] : reused} chosen={software} onchoose={choose} />
</div>
<div class="of-one">
  {#if graph === undefined}
    <Loading />
  {:else if graph === null}
    <Panel title="Dependencies"><p class="missing">The dependencies cannot be read.</p></Panel>
  {:else if software === undefined}
    <Panel title="Dependencies"><p class="missing">Not recorded</p></Panel>
  {:else}
    <DependencyPanel
      {software}
      made={again}
      origins={(origin ? [origin] : origins).filter(({ made: pieces }) =>
        pieces.some((piece) => piece.software === software),
      )}
      {unknown}
      needs={needsOf(graph)}
      failures={build.failures}
      {picked}
      onchoose={choose}
      onpick={pick}
    />
  {/if}
</div>
