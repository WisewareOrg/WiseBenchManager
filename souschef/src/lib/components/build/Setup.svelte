<!-- @component The setup section of a build page: BitBake's settings and the layers at their revisions. -->
<script lang="ts">
  import type { ReadyRecord } from '#lib/records';

  const { got }: { got: ReadyRecord } = $props();
  const settings = $derived(got.record.calls[0]?.settings ?? {});
  const layers = $derived(got.record.calls.at(-1)?.layers ?? {});
  const moved = $derived(new Map(got.layers?.changes.map((l) => [l.name, l.was])));
</script>

<section class="panel">
  <h2 class="head">Settings</h2>
  <dl class="small" style="margin-top: 12px">
    {#each Object.entries(settings) as [k, v] (k)}<div class="spread" style="padding: 3px 0">
        <dt class="mono dim">{k}</dt>
        <dd class="mono">{v}</dd>
      </div>{/each}
  </dl>
  <p class="small faint" style="margin-top: 12px">
    What BitBake prints before it starts.
  </p>
</section>
<section class="panel">
  <h2 class="head">Layers</h2>
  {#each Object.entries(layers) as [name, rev] (name)}
    <div class="spread small" style="padding: 3px 0">
      <span>{name}</span><span class="mono">
        {#if moved.has(name)}<span class="faint">{(moved.get(name) || 'new').slice(0, 24)} → </span>{/if}{rev.slice(
          0,
          48,
        )}
      </span>
    </div>
  {:else}<p class="empty">The layers were not recorded for this build.</p>{/each}
</section>
