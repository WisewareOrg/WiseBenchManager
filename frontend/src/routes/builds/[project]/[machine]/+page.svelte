<!-- @component The past builds of a project for one kind of machine. -->
<script lang="ts">
  import PastBuilds from '#lib/components/PastBuilds.svelte';
  import { machineName } from '#lib/names';

  const { params }: { params: { project: string; machine: string } } = $props();
</script>

<svelte:head><title>Builds · Souschef</title></svelte:head>

<h1>{`Builds, ${machineName(params.machine)}`}</h1>
{#key params}
  <PastBuilds project={params.project} machine={params.machine} />
{/key}
