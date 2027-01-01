<!-- @component The steps of a build that failed, each with the whole reason it gave. -->
<script lang="ts">
  import type { StepFailure } from '#lib/boundary';
  import { stepName } from '#lib/names';
  import Mark from './Mark.svelte';
  import Reason from './Reason.svelte';
  import StandsOut from './StandsOut.svelte';

  const { failures }: { failures: StepFailure[] } = $props();
</script>

<ul class="list" aria-label="Failed steps">
  {#each failures as { software, step, reason }, i (i)}
    <StandsOut as="li" look="red" class="row">
      <Mark state="failed" />
      <span>{`${software} ${stepName(step)}`}</span>
      <Reason text={reason ?? 'reason not recorded'} />
    </StandsOut>
  {/each}
</ul>
