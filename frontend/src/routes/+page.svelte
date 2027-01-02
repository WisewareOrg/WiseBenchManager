<!-- @component What is running and waiting, and what the caches hold. -->
<script lang="ts">
  import type { Now } from '#lib/boundary';
  import Loading from '#lib/components/Loading.svelte';
  import NowPanels from '#lib/components/NowPanels.svelte';
  import PageHead from '#lib/components/PageHead.svelte';
  import { getLive } from '#lib/live.svelte';

  const live = getLive();
  const topic = live.take(() => 'now');
  const now = $derived(topic.latest as Now | undefined);
</script>

<PageHead section="Live" />
<div class={['panels', { still: live.still }]}>
  {#if now && live.status}
    <NowPanels {now} time={live.time} jenkins={live.status.jenkins} />
  {:else}
    <Loading />
  {/if}
</div>
