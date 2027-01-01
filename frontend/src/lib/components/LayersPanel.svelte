<!-- @component The layers that differ from those of the build before, for each product of a build; products of which
the same is to be said share one list. -->
<script lang="ts">
  import type { ProductLayers, Run } from '#lib/boundary';
  import { layersOf, type SharedLayers } from '#lib/builds';
  import { versions } from '#lib/format';
  import { buildBefore, shortCommit } from '#lib/names';
  import Panel from './Panel.svelte';

  const { run, layers }: { run: Run; layers: ProductLayers[] } = $props();

  const groups = $derived(layersOf(layers));

  /** What is said before the changes: since which build, and for which products where that is not one for all. */
  function head({ products, count, since, changes }: SharedLayers): string {
    const names = groups.length > 1 ? products.join(', ') : '';
    const from = since ? `since ${buildBefore(run, since)}` : '';
    const how = count !== null && changes?.length ? `, ${String(changes.length)} of ${String(count)}` : '';
    return [names, from + how].filter(Boolean).join(' ');
  }
  /** What is said in place of a list of changes; empty when there is one. */
  function none({ count, since, changes }: SharedLayers): string {
    if (run.state === 'running') return 'Known once the run has finished';
    if (count === null) return 'Not recorded';
    if (!since) return 'There is no build before it to compare with.';
    if (!changes) return 'What changed is not recorded.';
    return changes.length === 0 ? 'None.' : '';
  }
  const short = (revision: string | null): string | null => revision && shortCommit(revision);
</script>

<Panel title="Layers that changed">
  {#each groups as group (group.products.join())}
    <div>
      {#if head(group)}<p class="minor">{head(group)}</p>{/if}
      {#if none(group)}
        <p class="missing">{none(group)}</p>
      {:else}
        <ul class="list" aria-label={group.products.join(', ')}>
          {#each group.changes ?? [] as { layer, was, now } (layer)}
            <li class="row cells of-layers">
              <span class="cut" title={layer}>{layer}</span>
              <span class="second" title={versions({ was, now })}>
                {versions({ was: short(was), now: short(now) })}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  {:else}
    <p class="missing">Not recorded</p>
  {/each}
</Panel>
