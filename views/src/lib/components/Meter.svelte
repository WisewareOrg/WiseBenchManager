<script lang="ts">
	let { done, total, label, tone = '' }: { done: number; total: number; label: string; tone?: string } = $props();
	const share = $derived(total > 0 ? Math.min(100, (done / total) * 100) : 0);
</script>

<div class="bar-label">
	<span class="small muted">{label}</span>
	<span class="mono small">{done.toLocaleString()} / {total.toLocaleString()} · {share.toFixed(0)}%</span>
	<div class="bar {tone}" role="progressbar" aria-label={label} aria-valuemin="0" aria-valuemax={total} aria-valuenow={done}>
		<span style="width: {share}%"></span>
	</div>
</div>
