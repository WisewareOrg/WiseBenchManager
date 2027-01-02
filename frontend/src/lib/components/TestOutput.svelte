<!-- @component What the test that is on has printed, read again whenever it has printed more. It stays at the end until
one scrolls up. -->
<script lang="ts">
  import { ask } from '#lib/ask';
  import { getTestOutput, type TestOutput } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';

  interface Props {
    job: string;
    run: string;
    part: string;
    /** How many lines it has printed. */
    printed: number | null;
  }
  const props: Props = $props();
  // Each a value of its own, since every message of the stream replaces the run that they come from.
  const job = $derived(props.job);
  const run = $derived(props.run);
  const part = $derived(props.part);
  const printed = $derived(props.printed);
  const live = getLive();

  /** The last answer there was, which stays while there is no newer one. */
  let kept: TestOutput | null = null;
  /** What the question is about: with how much the test has printed, so that it is asked again when that changes. */
  const about = $derived({ job, run, part, printed });
  const output = live.ask(async () => {
    kept = (await ask(getTestOutput(about.job, about.run, about.part))) ?? kept;
    return kept;
  });

  const text = $derived(output.latest?.lines?.join('\n') ?? '');
  /** What is said where there are no lines; empty until there is an answer. */
  const wordless = $derived.by(() => {
    if (output.latest === undefined) return '';
    if (output.latest === null) return 'This output cannot be read.';
    return output.latest.lines
      ? 'This test has printed nothing yet.'
      : 'The log does not tell which test printed what.';
  });

  let box: HTMLElement;
  let following = $state(true);
  $effect(() => {
    if (following && text !== '') box.scrollTop = box.scrollHeight;
  });

  function scrolled(): void {
    following = box.scrollHeight - box.clientHeight - box.scrollTop < 2;
  }
</script>

<div class="printed">
  <!-- Without a tabindex the keyboard cannot scroll the box in every browser. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div role="region" aria-label="What this test prints" tabindex="0" bind:this={box} onscroll={scrolled}>
    {#if output.latest?.lines?.length}{text}{:else}<span class="missing">{wordless}</span>{/if}
  </div>
  {#if !following}
    <button class="button" onclick={() => (following = true)}>Go to the end</button>
  {/if}
</div>
