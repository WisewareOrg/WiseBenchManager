<!-- @component What a project makes again for one kind of machine: what each piece of software costs in an average run,
the most first. -->
<script lang="ts">
  import type { MadeAgain } from '#lib/boundary';
  import { average, count } from '#lib/format';
  import Panel from './Panel.svelte';

  interface Props {
    /** Null when it cannot be read. */
    made: MadeAgain | null;
  }
  const { made }: Props = $props();

  /** How many pieces are shown at first. */
  const FIRST = 12;
  let deep = $state(false);

  const all = $derived(made?.software ?? []);
  const shown = $derived(deep ? all : all.slice(0, FIRST));
  const longest = $derived(Math.max(1, ...all.map(({ ms }) => ms)));
  /** What is said when there is nothing to list. */
  const none = $derived.by(() => {
    if (!made) return 'These figures cannot be read.';
    if (!made.software) return 'Not recorded';
    return made.runs === 0 ? 'No build yet.' : 'No software was made again.';
  });
</script>

{#snippet weighing()}newest runs count most{/snippet}

<Panel
  title="What is made again"
  columns={5}
  figure={all.length > 0 ? weighing : undefined}
  {deep}
  ondeep={all.length > FIRST ? () => (deep = !deep) : undefined}
>
  {#if made && all.length > 0}
    <div>
      <div class="row cells heads of-again">
        <span>Software</span><span class="wide"></span><span>In an average run</span><span>Made again in</span>
      </div>
      <ul class="list" aria-label="Software">
        {#each shown as { software, ms, runs } (software)}
          <li class="row cells of-again">
            <span class="cut" title={software}>{software}</span>
            <span class="wide"><i class="length" style:width={`${String((ms / longest) * 100)}%`}></i></span>
            <span>{average(ms)}</span>
            <span class="of">{`${String(runs)} of ${String(made.runs)} ${made.runs === 1 ? 'run' : 'runs'}`}</span>
          </li>
        {/each}
      </ul>
      {#if all.length > shown.length}
        <p class="row minor">{`and ${count(all.length - shown.length)} more`}</p>
      {/if}
    </div>
  {:else}
    <p class="missing">{none}</p>
  {/if}
</Panel>
