<!-- @component What the past builds of a project for one kind of machine made again, and what they found in the
build caches. -->
<script lang="ts">
  import PageHead from '#lib/components/PageHead.svelte';
  import PastCaches from '#lib/components/PastCaches.svelte';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<PageHead section="Caches" kind={params} />
{#key `${params.project} ${params.machine}`}
  <PastCaches project={params.project} machine={params.machine} />
{/key}
