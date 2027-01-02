<!-- @component The outputs that a build made again although a build cache can hold them, by the software they are of, the
most first. -->
<script lang="ts">
  import type { Output } from '#lib/boundary';
  import { outputsOf } from '#lib/builds';
  import { count } from '#lib/format';
  import { pressed } from '#lib/rows';
  import AndMore from './AndMore.svelte';
  import Icon from './Icon.svelte';
  import Panel from './Panel.svelte';

  const { outputs }: { outputs: Output[] | null } = $props();

  /** How many pieces of software are shown at first. */
  const FIRST = 12;
  let deep = $state(false);
  /** The software whose row is open; empty for none. */
  let open = $state('');

  const made = $derived(outputs ?? []);
  const all = $derived(outputsOf(made));
  const shown = $derived(deep ? all : all.slice(0, FIRST));
  const most = $derived(Math.max(...all.map(({ steps }) => steps.length)));
</script>

{#snippet sum()}{count(made.length)}{/snippet}

<Panel
  title="Outputs made again"
  columns={8}
  figure={all.length > 0 ? sum : undefined}
  {deep}
  ondeep={all.length > FIRST ? () => (deep = !deep) : undefined}
>
  {#if !outputs}
    <p class="missing">Not recorded</p>
  {:else if all.length === 0}
    <p class="missing">No output was made again.</p>
  {:else}
    <div>
      <div class="row cells heads of-outputs"><span>Software</span><span></span><span>Outputs</span></div>
      <ul class="opening" aria-label="Outputs made again">
        {#each shown as { software, steps } (software)}
          <li>
            <button
              class="row cells opens of-outputs"
              aria-expanded={open === software}
              onclick={() => (open = pressed(open, software))}
            >
              <span class="cut" title={software}>{software}</span>
              <span class="length" style:width={`${String((steps.length / most) * 100)}%`}></span>
              <span>{steps.length}</span>
              <Icon name="open" />
            </button>
            {#if open === software}<p class="card second">{steps.join(', ')}</p>{/if}
          </li>
        {/each}
      </ul>
      <AndMore all={all.length} shown={shown.length} />
    </div>
  {/if}
</Panel>
