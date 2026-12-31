<!--
  @component The time section of a build page: the longest chain and the longest tasks. `base` is the build's page
  address.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { chainBlocks, tasks, timeSay, timeline } from '$lib/buildview';
  import type { BuildRecord } from '$lib/records';
  import { dur } from '$lib/words';
  import Clock from './Clock.svelte';

  const { record, base }: { record: BuildRecord; base: string } = $props();
  const axis = $derived(timeline(record));
  const chain = $derived(record.calls.flatMap((c, i) => chainBlocks(c, axis.offsets[i])));
  const longest = $derived([...tasks(record)].sort((a, b) => b.end - b.start - (a.end - a.start)).slice(0, 15));
</script>

<section class="panel">
  <p class="dim" style="max-width: 80ch; margin-bottom: 20px">{timeSay(record)}</p>
  <Clock {record} {base} tall />
</section>
<div class="bake-cols">
  <section class="panel">
    <h2 class="head">The longest chain</h2>
    <p class="small dim" style="margin: 4px 0 12px">
      Tasks that had to run one after another, in order. A recipe is named when it changes.
    </p>
    {#each chain as b, i (i)}
      <div class="spread small" style="padding: 3px 0">
        <span>
          {#if chain[i - 1]?.recipe !== b.recipe}<a
              class="link"
              href={resolve(`${base}/recipes/${encodeURIComponent(b.recipe)}`)}
            >
              {b.recipe}
            </a>{/if}
        </span><span class="nums dim">
          {b.tasks === 1 ? '1 task' : `${String(b.tasks)} tasks`}, {dur(b.end - b.start)}
        </span>
      </div>
    {:else}<p class="empty">No task ran.</p>{/each}
  </section>
  <section class="panel">
    <h2 class="head">The fifteen longest tasks</h2>
    <p class="small dim" style="margin: 4px 0 12px">Each on its own; they overlapped.</p>
    {#each longest as t, i (i)}
      <div class="spread small" style="padding: 3px 0">
        <span>
          <a class="link" href={resolve(`${base}/recipes/${encodeURIComponent(t.recipe)}`)}>{t.recipe}</a>
          <span class="dim">{t.task.replace(/_/g, ' ')}</span>
        </span><span class="nums">{dur(t.end - t.start)}</span>
      </div>
    {:else}<p class="empty">No task ran.</p>{/each}
  </section>
</div>
