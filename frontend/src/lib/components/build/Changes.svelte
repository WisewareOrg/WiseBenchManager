<!--
  @component What came, went, grew or shrank between an earlier build's image and this one, the largest difference first.
-->
<script lang="ts">
  import type { Change, Since } from '#lib/boundary';
  import { plural, size } from '#lib/words';

  const { since, job, rootfs, limit = 40 }: { since: Since; job: string; rootfs: number; limit?: number } = $props();
  const kib = (n: number) => `${n < 0 ? '−' : '+'}${size(Math.abs(n) * 1024)}`;
  const say = (c: Change) => {
    if (!c.was) return `new, ${c.now}`;
    if (!c.now) return `gone, was ${c.was}`;
    return c.was === c.now ? c.now : `${c.was} → ${c.now}`;
  };
  const grown = $derived(rootfs - since.rootfs_kib);
</script>

<h2 class="head">Since {job} #{since.number}</h2>
<p class="dim" style="margin: 4px 0 12px">
  {#if grown === 0}The root filesystem is the same size.{:else}The root filesystem {grown > 0 ? 'grew' : 'shrank'} by
    {Math.abs(grown) < 1024 ? `${String(Math.abs(grown))} KiB` : size(Math.abs(grown) * 1024)}.{/if}
  {since.changes.length
    ? `${plural(since.changes.length, 'package')} came, went or changed.`
    : 'No package came, went or changed.'}
</p>
{#each since.changes.slice(0, limit) as c (c.name)}
  <div class="spread small" style="padding: 3px 0">
    <span><b style="font-weight: 600">{c.name}</b> <span class="faint">{say(c)}</span></span>
    <span class="nums dim">{kib(c.now_kib - c.was_kib)}</span>
  </div>
{/each}
{#if since.changes.length > limit}<p class="small faint">and {since.changes.length - limit} more</p>{/if}
