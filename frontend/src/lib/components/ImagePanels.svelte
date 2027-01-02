<!-- @component The software in an image that a build made, and how it differs from the image of that name before it. -->
<script lang="ts">
  import type { BuildImage, Run } from '#lib/boundary';
  import { count, size, versions } from '#lib/format';
  import { buildBefore } from '#lib/names';
  import AndMore from './AndMore.svelte';
  import Panel from './Panel.svelte';

  const { run, image }: { run: Run; image: BuildImage } = $props();
  const { name, software, since, changes } = $derived(image);

  /** How many rows of each list are shown at first. */
  const FIRST = 18;
  let deep = $state(false);
  let allChanges = $state(false);
  let sought = $state('');
  const held = $derived(software ?? []);
  const found = $derived(held.filter((one) => one.name.toLowerCase().includes(sought.trim().toLowerCase())));
  const shown = $derived(deep ? found : found.slice(0, FIRST));
  const changed = $derived(allChanges ? (changes ?? []) : (changes ?? []).slice(0, FIRST));

  /** How many changes there are since which image, as far as that is known. */
  const difference = $derived.by(() => {
    if (!since) return '';
    const from = `since ${buildBefore(run, since)}`;
    return changes?.length ? `${count(changes.length)} ${from}` : from;
  });
  /** What is said in place of a list of changes; empty when there is one. */
  const none = $derived.by(() => {
    if (run.state === 'running') return 'Known once the run has finished';
    if (!since) return 'There is no image before it to compare with.';
    if (!changes) return 'What changed is not recorded.';
    return changes.length === 0 ? 'Nothing.' : '';
  });
</script>

{#snippet sum()}{count(held.length)}{/snippet}
{#snippet before()}{difference}{/snippet}
{#snippet find()}
  <input class="find" type="text" placeholder="Find" aria-label="Find software" bind:value={sought} />
{/snippet}

<Panel
  title={`Software in ${name}`}
  columns={7}
  figure={software ? sum : undefined}
  controls={software ? find : undefined}
  {deep}
  ondeep={found.length > FIRST ? () => (deep = !deep) : undefined}
>
  {#if !software}
    <p class="missing">Not recorded</p>
  {:else if found.length === 0}
    <p class="missing">{sought ? 'No software of that name.' : 'There is no software in it.'}</p>
  {:else}
    <div>
      <div class="row cells heads of-packages"><span>Software</span><span>Version</span><span>Size</span></div>
      <ul class="list" aria-label={`Software in ${name}`}>
        {#each shown as one, i (i)}
          <li class="row cells of-packages">
            <span class="cut" title={one.name}>{one.name}</span>
            <span class="cut second" title={one.version}>{one.version}</span>
            <span class={{ minor: one.bytes === null }}>{one.bytes === null ? 'not recorded' : size(one.bytes)}</span>
          </li>
        {/each}
      </ul>
      <AndMore all={found.length} shown={shown.length} />
    </div>
  {/if}
</Panel>
<Panel
  title={`What changed in ${name}`}
  columns={5}
  figure={difference ? before : undefined}
  deep={allChanges}
  ondeep={changes && changes.length > FIRST ? () => (allChanges = !allChanges) : undefined}
>
  {#if none || !changes}
    <p class="missing">{none}</p>
  {:else}
    <div>
      <ul class="list" aria-label={`What changed in ${name}`}>
        {#each changed as change, i (i)}
          <li class="row cells of-versions">
            <span class="cut" title={change.name}>{change.name}</span>
            <span class="second">{versions(change)}</span>
          </li>
        {/each}
      </ul>
      <AndMore all={changes.length} shown={changed.length} />
    </div>
  {/if}
</Panel>
