<!-- @component The time of each test of a run as bars, in the order they ran, and what their colours mean. -->
<script lang="ts">
  import type { Result } from '#lib/boundary';
  import { resultName } from '#lib/names';
  import { endedIn, inOrder, meaningsOf, took } from '#lib/results';
  import Key from './Key.svelte';
  import OutcomeBars from './OutcomeBars.svelte';

  interface Props {
    results: Result[];
    /** How many tests there are; null when nobody has said. */
    total: number | null;
    now: number;
    /** Hears of a result whose bar is pressed, by its key. */
    onpress: (key: string) => void;
  }
  const { results, total, now, onpress }: Props = $props();

  const ordered = $derived(inOrder(results));
  const toCome = $derived(Math.max(0, (total ?? 0) - results.length));
  const meanings = $derived([
    ...meaningsOf(results),
    ...(toCome > 0 ? [{ word: 'still to come', colour: 'unmade' }] : []),
  ]);
  const bars = $derived(
    ordered.map(({ key, result }) => {
      const { words, tag } = resultName(result.name);
      const ms = took(result, now);
      const says = [`${words} ${tag}`.trim(), ...endedIn(result.outcome, ms)].join(', ');
      return {
        says,
        outcome: result.outcome,
        ms,
        onpress: () => {
          onpress(key);
        },
      };
    }),
  );
</script>

<div>
  <p class="caption">Time of each test, in the order they ran</p>
  <OutcomeBars title="Time of each test" {bars} {toCome} />
  <Key {meanings} />
</div>
