<!-- @component A piece of software on the timeline of a build. It opens to its steps. -->
<script lang="ts">
  import { average, duration } from '#lib/format';
  import { stepName } from '#lib/names';
  import type { Piece } from '#lib/builds';
  import StepBars from './StepBars.svelte';

  interface Props {
    piece: Piece;
    /** Whether the build made it again. */
    made: boolean;
    from: number;
    length: number;
    open: boolean;
    onpress: () => void;
  }
  const { piece, made, from, length, open, onpress }: Props = $props();
  const { software, steps, ms } = $derived(piece);
</script>

<li>
  <button class="timed opens" aria-expanded={open} onclick={onpress}>
    <span class="cut" title={software}>{software}</span>
    <StepBars {steps} {made} {from} {length} />
    <span>{average(ms)}</span>
  </button>
  {#if open}
    <ul class="steps" aria-label={`Steps of ${software}`}>
      {#each steps as step, i (i)}
        <li class="timed">
          <span class="cut second" title={stepName(step.step)}>{stepName(step.step)}</span>
          <StepBars steps={[step]} {made} {from} {length} />
          <span class="second took">
            <span class="unseen">{`from ${duration(step.start - from)} `}</span>{[
              average(step.ms),
              ...(step.state === 'passed' ? [] : [step.state]),
            ].join(', ')}
          </span>
        </li>
      {/each}
    </ul>
  {/if}
</li>
