<!-- @component A test of a run with its place, its outcome, its time and, when it failed, the whole reason it gave. It
opens to all that is known of it. -->
<script lang="ts">
  import type { Result, Run } from '#lib/boundary';
  import { fails, timeOf } from '#lib/results';
  import Icon from './Icon.svelte';
  import Mark from './Mark.svelte';
  import Reason from './Reason.svelte';
  import ResultDetail from './ResultDetail.svelte';
  import ResultLabel from './ResultLabel.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    /** What tells it from the others of its test run. */
    key: string;
    result: Result;
    /** Its place among the tests of its test run, counted from 1; null when that is not known. */
    place: number | null;
    /** How many tests there are. */
    total: number;
    now: number;
    open: boolean;
    onpress: () => void;
  }
  const { run, key, result, place, total, now, open, onpress }: Props = $props();
</script>

<StandsOut as="li" look={fails(result) ? 'red' : null} data-key={key}>
  <button class="row cells opens of-results" aria-expanded={open} onclick={onpress}>
    <Mark state={result.outcome} />
    <span class="minor">{place ?? ''}</span>
    <ResultLabel {result} />
    <span class="file minor cut" title={result.file}>{result.file.replace(/^.*\//, '')}</span>
    <span>{timeOf(result, now)}</span>
    <Icon name="open" />
  </button>
  {#if fails(result)}
    <Reason reason={result.reason} />
  {/if}
  {#if open}
    <ResultDetail {run} {result} place={place === null ? '' : `${String(place)} of ${String(total)}`} {now} />
  {/if}
</StandsOut>
