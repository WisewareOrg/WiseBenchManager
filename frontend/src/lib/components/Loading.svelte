<!-- @component A panel whose content is on its way, or that content alone within a panel that is there. -->
<script lang="ts">
  const { columns = 12, within = false }: { columns?: number; within?: boolean } = $props();
</script>

<section class={['loading', { panel: !within }]} aria-label="Loading" style:--columns={columns}>
  <i></i><i></i><i></i>
</section>
