<!-- @component The images that past builds of a project made for one kind of machine. -->
<script lang="ts">
  import PageHead from '#lib/components/PageHead.svelte';
  import PastImages from '#lib/components/PastImages.svelte';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<PageHead section="Images" kind={params} />
{#key `${params.project} ${params.machine}`}
  <PastImages project={params.project} machine={params.machine} />
{/key}
