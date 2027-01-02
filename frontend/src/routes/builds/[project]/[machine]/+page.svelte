<!-- @component The past builds of a project for one kind of machine. -->
<script lang="ts">
  import PageHead from '#lib/components/PageHead.svelte';
  import PastBuilds from '#lib/components/PastBuilds.svelte';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<PageHead section="Builds" kind={params} />
{#key `${params.project} ${params.machine}`}
  <PastBuilds project={params.project} machine={params.machine} />
{/key}
