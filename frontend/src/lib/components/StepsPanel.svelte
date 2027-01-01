<!-- @component A build that runs: how many of its steps are done, and which are on and for how long. -->
<script lang="ts">
  import type { Build } from '#lib/boundary';
  import { count, duration, share, since } from '#lib/format';
  import type { Named } from '#lib/names';
  import Gauge from './Gauge.svelte';
  import PartPanel from './PartPanel.svelte';

  interface Props {
    of: Named;
    build: Build;
    now: number;
  }
  const { of, build, now }: Props = $props();

  const working = $derived(
    build.working
      .map(({ software, step, since: from }) => ({ software, step: step.replaceAll('_', ' '), ms: since(from, now) }))
      .sort((a, b) => (b.ms ?? -1) - (a.ms ?? -1)),
  );
  const longest = $derived(Math.max(1, ...working.map(({ ms }) => ms ?? 0)));
</script>

<PartPanel {of} {now}>
  <div class="pair">
    {#if build.steps}
      <Gauge
        share={build.steps.done / build.steps.total}
        figure={share(build.steps.done, build.steps.total)}
        colour="live"
      >
        {`${count(build.steps.done)} of ${count(build.steps.total)} steps`}
      </Gauge>
    {:else}
      <p class="card missing">Not recorded</p>
    {/if}
    <div class="card">
      <p class="caption">Steps on now</p>
      {#if working.length > 0}
        <ul aria-label="Steps on now">
          {#each working as { software, step, ms }, i (i)}
            <li class="measured">
              <span class="cut" title={`${software} ${step}`}>{`${software} `}<span class="minor">{step}</span></span>
              <progress class="bar" aria-hidden="true" value={ms ?? 0} max={longest}></progress>
              <span class="amount">{duration(ms)}</span>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="minor">{build.steps ? 'Between steps' : 'No step reported yet'}</p>
      {/if}
    </div>
  </div>
</PartPanel>
