<script lang="ts">
	let { p, big = false, label = 'Progress' }: { p: number; big?: boolean; label?: string } = $props();
</script>

<div class="bar" class:big role="progressbar" aria-label={label} aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(p)}><i style="width:{p.toFixed(2)}%"></i></div>
