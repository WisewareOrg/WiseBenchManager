<!-- @component Steps of a build as bars on the time axis of the whole build. -->
<script lang="ts">
  import type { BuildStep } from '#lib/boundary';
  import { average } from '#lib/format';
  import { stepName } from '#lib/names';
  import { colourOf } from '#lib/builds';

  interface Props {
    steps: BuildStep[];
    /** Whether the build made the software again. */
    made: boolean;
    /** When the build started, and how long it took. */
    from: number;
    length: number;
  }
  const { steps, made, from, length }: Props = $props();

  const share = (ms: number): string => `${String((ms / length) * 100)}%`;
</script>

<span class="on-axis" aria-hidden="true">
  {#each steps as step, i (i)}
    <i
      title={`${stepName(step.step)}, ${average(step.ms)}`}
      style:left={share(step.start - from)}
      style:width={share(step.ms)}
      style:background={`var(--${colourOf(step, made)})`}
    ></i>
  {/each}
</span>
