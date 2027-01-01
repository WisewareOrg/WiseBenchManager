<!-- @component A test with its outcome, its time and, when it failed, the whole reason it gave. -->
<script lang="ts">
  import type { Result } from '#lib/boundary';
  import { fails, timeOf } from '#lib/results';
  import Mark from './Mark.svelte';
  import Reason from './Reason.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import StandsOut from './StandsOut.svelte';

  const { result, now }: { result: Result; now: number } = $props();
</script>

<StandsOut as="li" class="row result" look={fails(result) ? 'red' : null}>
  <Mark state={result.outcome} />
  <ResultLabel {result} />
  <span class="amount">{timeOf(result, now)}</span>
  {#if fails(result)}
    <Reason text={result.reason ?? 'reason not recorded'} />
  {/if}
</StandsOut>
