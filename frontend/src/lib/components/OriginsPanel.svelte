<!-- @component What set off all that a build made again, what cost the most first. One can be pressed, to see only
what came of it. -->
<script lang="ts">
  import type { Origin } from '#lib/dependencies';
  import { average } from '#lib/format';
  import Panel from './Panel.svelte';

  interface Props {
    origins: Origin[];
    /** What is said where there is none. */
    none: string;
    /** The key of the one that is pressed; empty for none. */
    picked: string;
    onpick: (key: string) => void;
  }
  const { origins, none, picked, onpick }: Props = $props();

  const most = $derived(Math.max(1, ...origins.map(({ ms }) => Number(ms))));
</script>

<Panel title="What set it off">
  {#if origins.length === 0}
    <p class="missing">{none}</p>
  {:else}
    <ul class="causes" aria-label="What set it off">
      {#each origins as { key, name, says, made, ms } (key)}
        <li>
          <button
            class="card cause"
            aria-pressed={key === picked}
            onclick={() => {
              onpick(key);
            }}
          >
            <span class="facts">
              <b title={name}>{name}</b>
              <span class="amount">{`${String(made.length)} made again`}</span>
            </span>
            {#if says}<span class="minor">{says}</span>{/if}
            {#if ms !== null}
              <span class="second">{average(ms)} of steps</span>
              <span class="length" style:width={`${String((ms / most) * 100)}%`}></span>
            {/if}
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</Panel>
