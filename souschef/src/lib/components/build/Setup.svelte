<!-- @component The setup section of a build page: BitBake's settings and the layers at their revisions. -->
<script lang="ts">
  import { changes } from '#lib/buildview';
  import type { BuildRecord, PreviousBuild } from '#lib/records';

  const { record, previous }: { record: BuildRecord; previous: PreviousBuild | null } = $props();
  const settings = $derived(record.calls[0]?.settings ?? {});
  const layers = $derived(record.calls.findLast((c) => c.layers)?.layers ?? {});
  const moved = $derived(new Map(changes(record, previous).layers.map((l) => [l.name, l.was])));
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
    Ten settings by name. Nothing else of BitBake's environment is kept.
  </p>
</section>
<section class="panel">
  <h2 class="head">Layers</h2>
  {#each Object.entries(layers) as [name, rev] (name)}
    <div class="spread small" style="padding: 3px 0">
      <span>{name}</span><span class="mono">
        {#if moved.has(name)}<span class="faint">{(moved.get(name) ?? 'new').slice(0, 24)} → </span>{/if}{rev.slice(
          0,
          48,
        )}
      </span>
    </div>
  {:else}<p class="empty">The layers were not recorded for this build.</p>{/each}
</section>
