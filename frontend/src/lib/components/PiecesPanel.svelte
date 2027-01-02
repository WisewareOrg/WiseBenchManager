<!-- @component The software that a build made again, the longest first. The field finds any piece of the build, what
came from the caches too. Pressing one chooses it. -->
<script lang="ts">
  import type { Rebuilt } from '#lib/boundary';
  import { average, count } from '#lib/format';
  import AndMore from './AndMore.svelte';
  import Panel from './Panel.svelte';

  interface Props {
    /** What to list; null when it was not recorded. */
    made: Rebuilt[] | null;
    /** Every piece of the build that it did not make again. */
    reused: string[];
    chosen: string | undefined;
    onchoose: (software: string) => void;
  }
  const { made, reused, chosen, onchoose }: Props = $props();

  /** How many pieces are shown at first. */
  const FIRST = 12;
  let deep = $state(false);
  let sought = $state('');

  const found = $derived.by(() => {
    const words = sought.trim().toLowerCase();
    const all = (made ?? []).map(({ software, ms }) => ({
      software,
      took: ms === null ? 'not recorded' : average(ms),
    }));
    if (!words) return all;
    return [...all, ...reused.map((software) => ({ software, took: made ? 'reused' : 'not recorded' }))].filter(
      ({ software }) => software.toLowerCase().includes(words),
    );
  });
  const shown = $derived(deep ? found : found.slice(0, FIRST));
  const none = $derived.by(() => {
    if (sought.trim()) return 'No software of that name.';
    return made ? 'Nothing.' : 'Not recorded';
  });
</script>

{#snippet sum()}{made && count(made.length)}{/snippet}

<Panel
  title="Made again"
  figure={made ? sum : undefined}
  {deep}
  ondeep={found.length > FIRST ? () => (deep = !deep) : undefined}
>
  <input class="find" type="text" placeholder="Find" aria-label="Find software" bind:value={sought} />
  {#if found.length === 0}
    <p class="missing">{none}</p>
  {:else}
    <div>
      <ul class="list" aria-label="Made again">
        {#each shown as { software, took } (software)}
          <li>
            <button
              class="row cells opens of-pieces"
              aria-pressed={software === chosen}
              onclick={() => {
                onchoose(software);
              }}
            >
              <span class="cut" title={software}>{software}</span>
              <span>{took}</span>
            </button>
          </li>
        {/each}
      </ul>
      <AndMore all={found.length} shown={shown.length} />
    </div>
  {/if}
</Panel>
