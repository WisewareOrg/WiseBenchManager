<!-- @component A state's mark: shape and colour together, so it never rests on colour alone. -->
<script lang="ts">
  const { state }: { state: string } = $props();
  const label = $derived(state === 'notreached' ? 'not reached' : state);
</script>

<span class="mark {state}" role="img" aria-label={label}>
  <svg viewBox="0 0 16 16" aria-hidden="true">
    {#if state === 'passed'}
      <path
        d="M3 8.5 6.5 12 13 4.5"
        fill="none"
        stroke="var(--ok)"
        stroke-width="2.4"
        stroke-linecap="round"
        stroke-linejoin="round"
      />
    {:else if state === 'failed'}
      <circle cx="8" cy="8" r="7.5" fill="var(--fail)" />
      <path d="m5.3 5.3 5.4 5.4m0-5.4-5.4 5.4" stroke="var(--ground)" stroke-width="2" stroke-linecap="round" />
    {:else if state === 'running'}
      <circle cx="8" cy="8" r="6.8" fill="none" stroke="var(--live)" stroke-width="1.6" />
      <circle class="core" cx="8" cy="8" r="3.6" fill="var(--live)" />
    {:else if state === 'notreached'}
      <circle
        cx="8"
        cy="8"
        r="6.2"
        fill="none"
        stroke="var(--line-strong)"
        stroke-width="1.6"
        stroke-dasharray="2.6 2.3"
      />
    {:else if state === 'unstable'}
      <path d="M8 1.8 15 14H1z" fill="var(--warn)" />
      <path d="M8 6v4m0 1.6v.6" stroke="var(--ground)" stroke-width="1.8" stroke-linecap="round" />
    {:else if state === 'aborted'}
      <circle cx="8" cy="8" r="6.5" fill="none" stroke="var(--off)" stroke-width="2" />
      <path d="m3.6 12.4 8.8-8.8" stroke="var(--off)" stroke-width="2" />
    {:else}
      <path d="M4 8h8" stroke="var(--off)" stroke-width="2.2" stroke-linecap="round" />
    {/if}
  </svg>
</span>
