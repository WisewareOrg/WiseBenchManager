<!-- @component The software in an image by its size, each piece with how it changed from image to image. -->
<script lang="ts">
  import type { ImageHistory, SoftwareHistory } from '#lib/boundary';
  import { pressed } from '#lib/builds';
  import { count, growth, size } from '#lib/format';
  import { asOf, latestSized, type ListView, pieceSizes, span } from '#lib/sizes';
  import Icon from './Icon.svelte';
  import Panel from './Panel.svelte';
  import SizeBars from './SizeBars.svelte';

  interface Props {
    history: ImageHistory;
    view: ListView;
    onview: (view: ListView) => void;
  }
  const { history, view, onview }: Props = $props();

  /** How many pieces are shown at first. */
  const FIRST = 12;

  const latest = $derived(latestSized(history));
  const older = $derived(asOf(history));
  const open = $derived(view.open);
  const images = $derived(history.images.filter(({ sized }) => sized).length);
  const found = $derived(
    history.software.filter(({ software }) => software.toLowerCase().includes(view.sought.trim().toLowerCase())),
  );
  /** The largest, and the open one wherever it stands. */
  const shown = $derived(
    found
      .filter(({ software }, i) => view.deep || i < FIRST || software === open)
      .map((piece) => ({ ...piece, now: piece.bytes[latest] ?? null })),
  );
  const grew = (piece: SoftwareHistory): string => (images > 1 ? growth(span(pieceSizes(history, piece)).grew) : '');

  /** Brings a row that opens into view. */
  function reveal(detail: HTMLElement): void {
    detail.scrollIntoView({ block: 'nearest' });
  }
</script>

{#snippet which()}{older}{/snippet}
{#snippet find()}
  <input
    class="find"
    type="text"
    placeholder="Find"
    aria-label="Find software"
    value={view.sought}
    oninput={({ currentTarget }) => {
      onview({ ...view, sought: currentTarget.value });
    }}
  />
{/snippet}

<Panel
  title="Software in the newest image"
  columns={5}
  figure={older ? which : undefined}
  controls={latest < 0 ? undefined : find}
  deep={view.deep}
  ondeep={history.software.length > FIRST
    ? () => {
        onview({ ...view, deep: !view.deep });
      }
    : undefined}
  folded={view.folded}
  onfold={(folded: boolean) => {
    onview({ ...view, folded });
  }}
>
  {#if latest < 0}
    <p class="missing">Not recorded</p>
  {:else}
    <div>
      <div class="row cells heads of-software">
        <span>Software</span><span>Version</span><span>Size</span>
        <span>{images > 1 ? `Over ${String(images)} images` : ''}</span>
      </div>
      <ul class="opening" aria-label="Software">
        {#each shown as piece (piece.software)}
          <li>
            <button
              class="row cells opens of-software"
              aria-expanded={piece.software === open}
              onclick={() => {
                onview({ ...view, open: pressed(open, piece.software) });
              }}
            >
              <span class="cut" title={piece.software}>{piece.software}</span>
              {#if piece.now === null}
                <span class="minor gone">no longer in it</span>
              {:else}
                <span class="cut second" title={piece.version}>{piece.version}</span>
                <span>{size(piece.now)}</span>
              {/if}
              <span>{grew(piece)}</span>
              <Icon name="open" />
            </button>
            {#if piece.software === open}
              <div class="card" {@attach reveal}>
                <SizeBars title={`Size of ${open} in each image`} sizes={pieceSizes(history, piece)} />
              </div>
            {/if}
          </li>
        {/each}
      </ul>
      {#if found.length === 0}
        <p class="row missing">Nothing by that name.</p>
      {:else if found.length > shown.length}
        <p class="row minor">{`and ${count(found.length - shown.length)} more`}</p>
      {/if}
    </div>
  {/if}
</Panel>
