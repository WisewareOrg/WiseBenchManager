<!-- @component What makes the page less than sure: what it shows may be out of date, or figures are not kept. -->
<script lang="ts">
  import { clock } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import StandsOut from './StandsOut.svelte';

  const live = getLive();
  const said = $derived.by(() => {
    if (live.lost) return [`Souschef has not answered since ${clock(live.heard)}. What is shown may be out of date.`];
    if (!live.status) return [];
    const { jenkins, keeping } = live.status;
    const all: string[] = [];
    if (!jenkins.ok) {
      const since = jenkins.at === null ? 'yet' : `since ${clock(jenkins.at)}. What is shown may be out of date`;
      all.push(`Jenkins has not answered ${since}.`);
    }
    if (keeping.error !== null) all.push(`Figures cannot be kept: ${keeping.error}.`);
    return all;
  });
</script>

<div role="status">
  {#each said as statement (statement)}
    <StandsOut as="p" look="yellow" class="statement">{statement}</StandsOut>
  {/each}
</div>
