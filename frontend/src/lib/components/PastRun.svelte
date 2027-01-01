<!-- @component The run that a row of the past is of; it stands out when what the row shows failed. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { PartState } from '#lib/boundary';
  import { runPage } from '#lib/paths';
  import RunName from './RunName.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    job: string;
    run: string;
    /** How what the row shows ended. */
    state: PartState;
    /** The part that the row leads to, when it is a link. */
    part?: string;
  }
  const { job, run, state, part }: Props = $props();
</script>

<StandsOut look={state === 'failed' ? 'red' : null} class={['name', { chip: state === 'failed' }]}>
  {#if part === undefined}
    <RunName {job} {run} />
  {:else}
    <a class="name" href={resolve(runPage(job, run, part))}><RunName {job} {run} /></a>
  {/if}
</StandsOut>
