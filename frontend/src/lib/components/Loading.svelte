<!-- @component A panel whose content is on its way. -->
<script lang="ts">
  const { columns = 12 }: { columns?: number } = $props();
</script>

<section class="panel loading" aria-label="Loading" style:--columns={columns}><i></i><i></i><i></i></section>
