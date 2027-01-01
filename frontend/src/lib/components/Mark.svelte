<!-- @component A state's mark: a shape of its own with a colour and a label, so it never rests on colour alone. -->
<script lang="ts">
  import type { PartState, ResultOutcome } from '#lib/boundary';

  interface Look {
    label: string;
    colour: string;
    /** The filled part, and the lines over it. */
    solid: string;
    line: string;
    lineColour?: string;
    dashes?: string;
  }

  const DISC = 'M8 .5a7.5 7.5 0 1 1 0 15 7.5 7.5 0 1 1 0-15';
  const CORE = 'M8 5a3 3 0 1 1 0 6 3 3 0 1 1 0-6';
  const SQUARE = 'M5 3h6a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z';
  const RING = 'M8 1.8a6.2 6.2 0 1 1 0 12.4 6.2 6.2 0 1 1 0-12.4';
  const DASH = 'M3.5 8h9';
  const CROSS = {
    colour: 'var(--fail)',
    solid: DISC,
    line: 'M5.2 5.2l5.6 5.6M10.8 5.2l-5.6 5.6',
    lineColour: 'var(--on-fail)',
  };
  const LOOKS: Record<PartState | ResultOutcome, Look> = {
    passed: { label: 'passed', colour: 'var(--ok)', solid: '', line: 'M3 8.5l3.3 3.3L13 4.7' },
    failed: { label: 'failed', ...CROSS },
    error: { label: 'error', ...CROSS },
    stopped: { label: 'stopped', colour: 'var(--off)', solid: SQUARE, line: '' },
    running: { label: 'running', colour: 'var(--live)', solid: CORE, line: RING },
    waiting: { label: 'waiting', colour: 'var(--off)', solid: '', line: RING, dashes: '2.5 2.5' },
    notrun: { label: 'not run', colour: 'var(--off)', solid: '', line: DASH },
    skipped: { label: 'skipped', colour: 'var(--off)', solid: '', line: DASH },
    unfinished: { label: 'unfinished', colour: 'var(--off)', solid: SQUARE, line: '' },
    unknown: { label: 'unknown', colour: 'var(--off)', solid: '', line: DASH },
  };

  const { state }: { state: PartState | ResultOutcome } = $props();
  const look = $derived(LOOKS[state]);
</script>

<svg class="mark" viewBox="0 0 16 16" role="img" aria-label={look.label} style:color={look.colour}>
  <path class={{ pulse: state === 'running' }} d={look.solid} fill="currentColor" />
  <path
    d={look.line}
    fill="none"
    stroke={look.lineColour ?? 'currentColor'}
    stroke-width="2"
    stroke-linecap="round"
    stroke-dasharray={look.dashes}
  />
</svg>
