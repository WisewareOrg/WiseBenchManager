<!--
  @component The time section of a build page: the recipes and the tasks that took longest. `base` is the build's page
  address.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { recipes, tasks, timeSay } from '#lib/buildview';
  import type { BuildRecord } from '#lib/boundary';
  import { dur, plural } from '#lib/words';
  import Clock from './Clock.svelte';

  const { record, base }: { record: BuildRecord; base: string } = $props();
  const slowest = $derived(
    recipes(record)
      .filter((r) => r.ran)
      .slice(0, 15),
  );
  const longest = $derived([...tasks(record)].sort((a, b) => b.end - b.start - (a.end - a.start)).slice(0, 15));
</script>

<section class="panel">
  <p class="dim" style="max-width: 80ch; margin-bottom: 20px">{timeSay(record)}</p>
  <Clock {record} tall />
</section>
<div class="bake-cols">
  <section class="panel">
    <h2 class="head">The slowest recipes</h2>
    <p class="small dim" style="margin: 4px 0 12px">Task times added up; tasks overlapped.</p>
    {#each slowest as r (r.recipe)}
      <div class="spread small" style="padding: 3px 0">
        <a class="link" href={resolve(`${base}/recipes/${encodeURIComponent(r.recipe)}`)}>{r.recipe}</a>
        <span class="nums dim">{plural(r.ran, 'task')}, {dur(r.taskMs) || '0 s'}</span>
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
