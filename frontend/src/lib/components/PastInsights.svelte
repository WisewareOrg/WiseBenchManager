<!-- @component What the past tests of a project tell on one kind of machine: what is left to each limit, how often each
test passes, and how each ended in each run. -->
<script lang="ts">
  import { ask } from '#lib/ask';
  import { getInsights } from '#lib/boundary';
  import { getLive } from '#lib/live.svelte';
  import EveryPanel from './EveryPanel.svelte';
  import LeastPanel from './LeastPanel.svelte';
  import Loading from './Loading.svelte';
  import RoomPanel from './RoomPanel.svelte';
  import ZeroPanel from './ZeroPanel.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();

  const answer = live.ask(() => ask(getInsights(project, machine)));
  const insights = $derived(answer.latest);

  /** The panels that show all they have, over the whole width. */
  let roomDeep = $state(false);
  let leastDeep = $state(false);
</script>

<div class="panels">
  {#if insights === null}
    <p>These figures cannot be read.</p>
  {:else if insights === undefined}
    <Loading columns={7} />
    <Loading columns={5} />
  {:else if insights.until === null}
    <p>No test yet.</p>
  {:else}
    <RoomPanel
      {project}
      {machine}
      margins={insights.margins}
      none={insights.zero.length > 0 ? 'No value has a limit other than zero.' : 'Not recorded'}
      deep={roomDeep}
      ondeep={() => (roomDeep = !roomDeep)}
    />
    <div class={['beside rates', { deep: roomDeep || leastDeep }]}>
      <LeastPanel
        {project}
        {machine}
        tests={insights.reliability}
        deep={leastDeep}
        ondeep={() => (leastDeep = !leastDeep)}
      />
      <ZeroPanel
        {project}
        {machine}
        margins={insights.zero}
        none={insights.margins.length > 0 ? 'No value has a limit of zero.' : 'Not recorded'}
      />
    </div>
    {#if insights.reliability.length > 0}<EveryPanel tests={insights.reliability} />{/if}
  {/if}
</div>
