<!-- @component The files that a run kept, each to download for as long as Jenkins has it. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import { size } from '#lib/format';
  import { fileOf } from '#lib/paths';
  import { foldedOnPhone } from '#lib/view.svelte';
  import Panel from './Panel.svelte';

  const { run }: { run: Run } = $props();
  const view = foldedOnPhone();

  /** A name cut in its middle, so that its beginning and its ending stay. */
  const cut = (path: string): string => path.replace(/^(.{24}).{8,}(.{24})$/, '$1…$2');
  const none = $derived.by(() => {
    if (run.files === null) return 'Not recorded';
    if (run.filesGoneEarly) return 'This run kept files that Jenkins deleted before Souschef saw them.';
    return run.state === 'running' ? 'No files yet.' : 'This run kept no files.';
  });
</script>

<Panel title="Files of this run" columns={7} {view}>
  {#snippet figure()}
    {#if run.files?.length}<span>{run.files.length}</span>{/if}
  {/snippet}
  {#if run.files?.length}
    <ul class="list" aria-label="Files of this run">
      {#each run.files as file (file.path)}
        <li class="row file">
          <span class="mono path" title={file.path}>{cut(file.path)}</span>
          <span class="amount">{file.size === null ? 'not recorded' : size(file.size)}</span>
          {#if file.deleted}
            <span class="minor">deleted</span>
          {:else}
            <a class="button" href={fileOf(run.job, run.run, file.path)} download>Download</a>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="missing">{none}</p>
  {/if}
</Panel>
