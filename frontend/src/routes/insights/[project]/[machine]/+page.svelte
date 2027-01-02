<!-- @component What the past tests of a project tell on one kind of machine. -->
<script lang="ts">
  import PageHead from '#lib/components/PageHead.svelte';
  import PastInsights from '#lib/components/PastInsights.svelte';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<PageHead section="Insights" kind={params} />
{#key `${params.project} ${params.machine}`}
  <PastInsights project={params.project} machine={params.machine} />
{/key}
