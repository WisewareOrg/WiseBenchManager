<!-- @component The panel of a part that runs: which one it is, for how long it has run, and what it is at. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { duration, silence, since } from '#lib/format';
  import type { Named } from '#lib/names';
  import Commit from './Commit.svelte';
  import Panel from './Panel.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    of: Named;
    now: number;
    children: Snippet;
  }
  const { of, now, children }: Props = $props();
  const where = $derived(`${of.machine}${of.during && `, during ${of.during}`}`);
</script>

<Panel title={`${of.name} ${where}`}>
  {#snippet heading()}
    <span>{of.name}</span>
    <span class="of">{where}</span>
  {/snippet}
  {#snippet figure()}
    <Commit commit={of.part.commit} />
    {#if of.part.silent}
      <StandsOut look="yellow" class="chip">{`silent for ${silence(since(of.part.lastOutputAt, now))}`}</StandsOut>
    {/if}
    <span>{`running ${duration(since(of.part.startedAt, now))}`}</span>
  {/snippet}
  {@render children()}
</Panel>
