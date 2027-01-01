<!-- @component What takes the space in an image, as a map: the area of a tile is the size of a piece of software. -->
<script lang="ts">
  import type { ImageHistory } from '#lib/boundary';
  import { size } from '#lib/format';
  import { asOf, latestSized, tiles } from '#lib/sizes';
  import Panel from './Panel.svelte';

  interface Props {
    history: ImageHistory;
    /** The piece that is open in the list of software. */
    chosen: string;
    onchoose: (software: string) => void;
  }
  const { history, chosen, onchoose }: Props = $props();

  /** How many pieces have a tile of their own. */
  const OWN = 30;
  /** How wide the map is for its height where tiles are laid out; it may be drawn a little wider or narrower. */
  const RATIO = 2.5;

  /** What the latest image with sizes holds, the largest first. */
  const pieces = $derived(
    history.software
      .map(({ software, bytes }) => ({ software, bytes: bytes[latestSized(history)] ?? 0 }))
      .filter(({ bytes }) => bytes > 0),
  );
  const own = $derived(pieces.slice(0, OWN));
  const others = $derived(pieces.slice(OWN));
  const rest = $derived(others.reduce((sum, { bytes }) => sum + bytes, 0));
  const places = $derived(
    tiles([...own.map(({ bytes }) => bytes), ...(rest > 0 ? [rest] : [])], RATIO).map(
      ({ left, top, width, height }) =>
        `left: ${String(left * 100)}%; top: ${String(top * 100)}%; width: ${String(width * 100)}%; height: ${String(height * 100)}%`,
    ),
  );
  const more = $derived(`and ${String(others.length)} more, ${size(rest)}`);
</script>

{#snippet which()}{asOf(history) || 'newest image'}{/snippet}

<Panel title="What takes the space" columns={5} figure={pieces.length > 0 ? which : undefined}>
  {#if pieces.length > 0}
    <div class="map">
      {#each own as { software, bytes }, i (software)}
        <button
          style={places[i]}
          aria-label={`${software}, ${size(bytes)}`}
          title={`${software}, ${size(bytes)}`}
          aria-current={software === chosen}
          onclick={() => {
            onchoose(software);
          }}
        >
          <span>{software}</span><span>{size(bytes)}</span>
        </button>
      {/each}
      {#if rest > 0}
        <div role="img" style={places[own.length]} aria-label={more} title={more}>
          <span>{`${String(others.length)} more`}</span><span>{size(rest)}</span>
        </div>
      {/if}
    </div>
  {:else}
    <p class="missing">Not recorded</p>
  {/if}
</Panel>
