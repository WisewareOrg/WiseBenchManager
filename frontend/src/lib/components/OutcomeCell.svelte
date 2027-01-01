<!-- @component How a test ended in one run, as a cell among others. Nothing is drawn for a run that did not hold it. -->
<script lang="ts">
  import type { ResultOutcome } from '#lib/boundary';
  import { OUTCOMES } from '#lib/results';

  const { outcome, says }: { outcome: ResultOutcome | undefined; says: string } = $props();
</script>

<i role="img" aria-label={says} title={says} style:background={outcome && `var(--${OUTCOMES[outcome].colour})`}></i>
