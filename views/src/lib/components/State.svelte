<script lang="ts">
	let { state, label }: { state: string; label?: string } = $props();
	const glyph: Record<string, string> = {
		passed: '✓', failed: '✕', running: '●', unstable: '▲', aborted: '⊘', skipped: '○', queued: '◌', unknown: '?',
		busy: '●', idle: '○', offline: '✕'
	};
</script>

<span class="chip {state}"><span class={state === 'running' ? 'pulse' : ''} aria-hidden="true">{glyph[state] ?? '?'}</span>{label ?? state}</span>
