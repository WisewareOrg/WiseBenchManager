<!-- @component What each machine does now. That one does nothing is worth as much as any other answer, and that one is
offline may be on purpose, so neither stands out. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { Machine, Run } from '#lib/boundary';
  import { partName, shortRunName, wholeRunName } from '#lib/names';
  import { livePage } from '#lib/paths';
  import Mark from './Mark.svelte';
  import Panel from './Panel.svelte';

  interface Props {
    /** Null until Jenkins has said which there are. */
    machines: Machine[] | null;
    /** The unfinished runs, which the machines work on. */
    runs: Run[];
  }
  const { machines, runs }: Props = $props();

  /** What is said of a machine beside what it works on; empty where that says it all. */
  function stateOf({ state, reason, on }: Machine): string {
    if (state === 'offline') return `offline: ${reason ?? 'no reason given'}`;
    if (state === 'idle') return 'doing nothing';
    return on.length === 0 ? 'busy' : '';
  }
  const rows = $derived(
    (machines ?? []).map((machine) => ({
      name: machine.name,
      said: stateOf(machine),
      works: machine.on.map((work) => ({
        part: partName(work, runs),
        run: shortRunName(work.job, work.run),
        whole: wholeRunName(work.job, work.run),
        page: livePage(work.job, work.run, ...(work.part === null ? [] : [work.part])),
      })),
    })),
  );
</script>

<Panel title="Machines">
  {#if rows.length > 0}
    <ul class="machines" aria-label="Machines">
      {#each rows as { name, said, works } (name)}
        <li>
          <b>{name}</b>
          <span class="doing">
            {#if works.length > 0}<Mark state="running" />{/if}
            <span class="stack">
              {#if said}<span title={said}>{said}</span>{/if}
              {#each works as work (work.page)}
                <a href={resolve(work.page)} title={work.whole}>
                  {#if work.part}{`${work.part}, `}{/if}<span class="whole">{work.run}</span>
                </a>
              {/each}
            </span>
          </span>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="missing">{machines ? 'Jenkins has no machine.' : 'Not read'}</p>
  {/if}
</Panel>
