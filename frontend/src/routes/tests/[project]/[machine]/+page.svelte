<!-- @component The past test runs of a project on one kind of machine. -->
<script lang="ts">
  import PageHead from '#lib/components/PageHead.svelte';
  import PastTests from '#lib/components/PastTests.svelte';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<PageHead section="Tests" kind={params} />
{#key `${params.project} ${params.machine}`}
  <PastTests project={params.project} machine={params.machine} />
{/key}
