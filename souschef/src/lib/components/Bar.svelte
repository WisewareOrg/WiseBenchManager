<!-- @component A progress bar: `p` is the percentage done, `big` draws it thicker. -->
<script lang="ts">
  const { p, big = false, label = 'Progress' }: { p: number; big?: boolean; label?: string } = $props();
</script>

<div
  class={['bar', { big }]}
  role="progressbar"
  aria-label={label}
  aria-valuemin="0"
  aria-valuemax="100"
  aria-valuenow={Math.round(p)}
>
  <i style="width:{p.toFixed(2)}%"></i>
</div>
