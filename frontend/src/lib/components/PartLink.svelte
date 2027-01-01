<!-- @component A part of a run to choose: how it stands, how long it took and, while it waits, what for. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { Run } from '#lib/boundary';
  import { duration, silence, since } from '#lib/format';
  import { holderName, type Named } from '#lib/names';
  import Mark from './Mark.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    of: Named;
    href: string;
    chosen: boolean;
    now: number;
  }
  const { run, of, href, chosen, now }: Props = $props();
  const part = $derived(of.part);

  const time = $derived.by(() => {
    if (part.holder) return holderName(part.holder, run, part, 'after');
    if (part.state === 'notrun') return 'not run';
    return duration(part.state === 'running' ? since(part.startedAt, now) : part.durationMs);
  });
</script>

<a class="button part" href={resolve(href)} aria-current={chosen || undefined} data-sveltekit-reset="false">
  <Mark state={part.state} />
  <b>{of.name}</b>
  {#if part.silent}
    <StandsOut look="yellow" class="chip">{`silent for ${silence(since(part.lastOutputAt, now))}`}</StandsOut>
  {/if}
  <span class="second">{time}</span>
  {#if of.during}<span class="second">{`during ${of.during}`}</span>{/if}
</a>
