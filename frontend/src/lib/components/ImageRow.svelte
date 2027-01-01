<!-- @component A past image: its size and how it differs from the one before. It opens to the software that differs. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { ImageRow, SoftwareChange } from '#lib/boundary';
  import { growth, size } from '#lib/format';
  import { shortRunName } from '#lib/names';
  import { runPage } from '#lib/paths';
  import Commit from './Commit.svelte';
  import Icon from './Icon.svelte';
  import RunName from './RunName.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    row: ImageRow;
    open: boolean;
    onpress: () => void;
  }
  const { row, open, onpress }: Props = $props();
  const { job, run, part, state, bytes, since, changes } = $derived(row);

  const pieces = $derived.by(() => {
    if (!since) return '';
    if (!changes) return 'not recorded';
    return changes.length === 0 ? 'none' : `${String(changes.length)} ${changes.length === 1 ? 'piece' : 'pieces'}`;
  });
  /** What the opened row says before its list, or in place of one. */
  const summary = $derived.by(() => {
    if (!since) return 'There is no image before it to compare with.';
    if (!changes) return 'What changed is not recorded.';
    const before = `since ${shortRunName(since.job, since.run)}`;
    return changes.length === 0 ? `No software changed ${before}.` : `Changed ${before}`;
  });

  function versions({ was, now }: SoftwareChange): string {
    if (was === null) return ['added', now].join(' ');
    if (now === null) return `removed ${was}`;
    return was === now ? 'same version' : `${was} to ${now}`;
  }
</script>

<li>
  <button class="row cells opens of-images" aria-expanded={open} onclick={onpress}>
    <StandsOut look={state === 'failed' ? 'red' : null} class={['name', { chip: state === 'failed' }]}>
      <RunName {job} {run} />
    </StandsOut>
    <span>{bytes === null ? 'not recorded' : size(bytes)}</span>
    <span>{since ? growth(row.grew) : 'first'}</span>
    <span class="pieces">{pieces}</span>
    <Icon name="open" />
  </button>
  {#if open}
    <div class="card">
      <p class="caption">{summary}</p>
      {#if changes?.length}
        <ul class="list" aria-label="What changed">
          {#each changes as change (change.software)}
            <li class="row cells of-changes">
              <span class="cut" title={change.software}>{change.software}</span>
              <span class="second">{versions(change)}</span>
              <span>{growth(change.grew)}</span>
            </li>
          {/each}
        </ul>
      {/if}
      <div class="facts">
        <a class="button" href={resolve(runPage(job, run, part))}>Open the run</a>
        <Commit commit={row.commit} />
      </div>
    </div>
  {/if}
</li>
