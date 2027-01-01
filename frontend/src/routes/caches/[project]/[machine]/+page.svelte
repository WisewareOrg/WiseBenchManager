<!-- @component What a project makes again, and what its past builds for one kind of machine found in the build caches. -->
<script lang="ts">
  import PageHead from '#lib/components/PageHead.svelte';
  import PastCaches from '#lib/components/PastCaches.svelte';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<PageHead section="Caches" kind={params} />
{#key `${params.project} ${params.machine}`}
  <PastCaches project={params.project} machine={params.machine} />
{/key}
